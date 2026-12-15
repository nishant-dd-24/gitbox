//go:build integration

package test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/session"
)

// A program in the sandbox reaches the host's egress proxy only through
// the forwarded port, and the proxy refuses what the allowlist does not
// name (net-proxy-only, net-allowlist).
func TestSandboxEgressGoesThroughProxy(t *testing.T) {
	script := `
echo "proxy=$HTTPS_PROXY"
probe() {
	exec 3<>/dev/tcp/127.0.0.1/3128 || { echo "no forwarder"; return; }
	printf "$1" >&3
	IFS= read -r line <&3
	echo "status: $line"
	exec 3<&-
}
probe 'CONNECT example.com:443 HTTP/1.1\r\n\r\n'
probe 'CONNECT 1.1.1.1:443 HTTP/1.1\r\n\r\n'
probe 'GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n'
(exec 4<>/dev/tcp/1.1.1.1/443) 2>/dev/null && echo "direct: connected" || echo "direct: failed"
`
	p, msgs, outPath := sessionParams(t, "", "/bin/bash", "-c", script)
	p.Config.Network.Allow = []string{"github.com"}
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	b, _ := os.ReadFile(outPath)
	out := string(b)
	for _, want := range []string{
		"proxy=http://127.0.0.1:3128",
		"status: HTTP/1.1 403 Forbidden", // not on the allowlist / IP literal
		"status: HTTP/1.1 405 Method Not Allowed",
		"direct: failed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
	if strings.Count(out, "status: HTTP/1.1 403") != 2 {
		t.Errorf("want two refusals:\n%s", out)
	}
	if !strings.Contains(msgs.String(), "egress: refused example.com:443: example.com:443 is not on the egress allowlist") {
		t.Errorf("refusal not logged:\n%s", msgs)
	}
}

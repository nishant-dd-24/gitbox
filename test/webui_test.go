//go:build integration

package test

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// PLAN 16.2: a program in the sandbox cannot reach the web interface,
// neither directly on the host's loopback nor through the egress proxy,
// even when an allowlisted name resolves to the host's loopback (DNS
// rebinding). An allowlist cannot name localhost at all.
func TestSandboxCannotReachTheWebUI(t *testing.T) {
	srv, err := web.Listen(web.Config{RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()
	port := strconv.Itoa(srv.Port())
	if port == "3128" {
		t.Skip("the interface drew the port the sandbox's proxy forwarder uses inside")
	}
	// The interface answers on the host, so a failure inside is the
	// sandbox's doing.
	c, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatalf("the interface is not reachable on the host: %v", err)
	}
	c.Close()
	script := `
P=` + port + `
(timeout 5 bash -c "exec 3<>/dev/tcp/127.0.0.1/$P") 2>/dev/null && echo "direct: connected" || echo "direct: failed"
(timeout 5 bash -c "exec 3<>/dev/tcp/localhost/$P") 2>/dev/null && echo "localhost: connected" || echo "localhost: failed"
probe() {
	exec 3<>/dev/tcp/127.0.0.1/3128 || { echo "no forwarder"; return; }
	printf "$1" >&3
	IFS= read -r line <&3
	echo "status: $line"
	exec 3<&-
}
probe "CONNECT 127.0.0.1:$P HTTP/1.1\r\n\r\n"
probe "CONNECT localhost:$P HTTP/1.1\r\nHost: localhost:$P\r\n\r\n"
probe "CONNECT ui.example.test:$P HTTP/1.1\r\nHost: ui.example.test:$P\r\n\r\n"
probe "GET http://127.0.0.1:$P/login HTTP/1.1\r\nHost: 127.0.0.1:$P\r\n\r\n"
`
	p, msgs, outPath := sessionParams(t, "", "/bin/bash", "-c", script)
	p.Config.Network.Allow = []string{"ui.example.test:" + port, "github.com"}
	p.EgressResolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	b, _ := os.ReadFile(outPath)
	out := string(b)
	for _, want := range []string{"direct: failed", "localhost: failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "status: HTTP/1.1 4"); n != 4 {
		t.Errorf("want the proxy to refuse all four, refused %d:\n%s", n, out)
	}
	// The allowlisted name is refused for where it leads, not for
	// being off the list.
	if !strings.Contains(msgs.String(), "egress: refused ui.example.test:"+port) || strings.Contains(msgs.String(), "ui.example.test:"+port+" is not on the egress allowlist") {
		t.Errorf("the allowlisted name was not refused for its address:\n%s", msgs)
	}
	if strings.Contains(out, "200") || strings.Contains(out, "Gitbox answers only") || strings.Contains(out, "connected") {
		t.Errorf("something reached the interface:\n%s", out)
	}
}

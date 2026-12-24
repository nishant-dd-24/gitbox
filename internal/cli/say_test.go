//go:build !windows

package cli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// D-042: Gitbox's own messages carry errors and findings with text from
// the sandbox, engines and GitHub.
func TestMessagesShowHostileText(t *testing.T) {
	var out bytes.Buffer
	for _, h := range textsafe.Hostile {
		sayf(&out, "gitbox: %v\n", errors.New(h))
		sayln(&out, "gitbox:", h)
		printFindings(&out, []backend.Finding{{Capability: "mounts", Detail: h}})
	}
	if textsafe.HasControl(out.String()) {
		t.Fatalf("control characters in messages:\n%q", out.String())
	}
	var f bytes.Buffer
	printFindings(&f, []backend.Finding{{Capability: "mounts", Detail: "a\nforged [ok  ] line"}})
	if bytes.Count(f.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("a finding spans lines: %q", f.String())
	}
}

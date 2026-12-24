//go:build !windows

package backend_test

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// Both backends implement the session lifecycle (D-037).
var (
	_ backend.SessionBackend = (*bwrap.Backend)(nil)
	_ backend.SessionBackend = (*container.Backend)(nil)
	_ backend.Sandbox        = (*bwrap.Sandbox)(nil)
	_ backend.Sandbox        = (*container.Sandbox)(nil)
)

// D-042: findings carry text from inside the sandbox.
func TestDescribeShowsHostileText(t *testing.T) {
	var f verify.Findings
	for _, h := range textsafe.Hostile {
		f = append(f, verify.Finding{Check: h, Detail: h}, verify.Finding{Check: "mount", OK: true, Detail: h})
	}
	out := backend.Describe(f)
	if textsafe.HasControl(out) {
		t.Fatalf("control characters in findings:\n%q", out)
	}
	if n := strings.Count(out, "\n"); n != len(f) {
		t.Fatalf("%d lines for %d findings", n, len(f))
	}
}

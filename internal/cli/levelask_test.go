//go:build !windows

package cli

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// On a terminal the command asks.
func TestLevelAsksOnTerminal(t *testing.T) {
	_, run, load := levelCommand(t)
	if code, _, errs := run(nil, "advanced"); code != ExitOK {
		t.Fatalf("%d %s", code, errs)
	}
	answer := func(a string) (int, string, string) {
		t.Helper()
		m, s, err := pty.Open()
		if err != nil {
			t.Skipf("no pty: %v", err)
		}
		defer m.Close()
		defer s.Close()
		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := m.Read(buf); err != nil {
					return
				}
			}
		}()
		m.Write([]byte(a + "\n"))
		return run(s)
	}
	if code, out, _ := answer("3"); code != ExitOK || load().UI.Experience != config.Expert || !strings.Contains(out, "Choose 1, 2 or 3") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := answer(""); code != ExitOK || load().UI.Experience != config.Expert || !strings.Contains(out, "Unchanged") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errs := answer("9"); code != ExitUsage || load().UI.Experience != config.Expert || !strings.Contains(errs, "nothing changed") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, _ := answer("beginner"); code != ExitOK || load().UI.Experience != config.Beginner {
		t.Fatalf("by name: %d", code)
	}
}

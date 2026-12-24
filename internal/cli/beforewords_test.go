package cli

import (
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

func TestBeforeWords(t *testing.T) {
	for action, want := range map[string]string{
		"discard":     "before you undid changes to 2 files",
		"bring-files": "before you brought back 2 files",
		"pull":        "before you got the latest",
		"reset":       "before you went back to an earlier checkpoint",
		"":            "taken before a Git operation",
		"new-thing":   "taken before a Git operation", // from a newer Gitbox
	} {
		m := &recovery.Manifest{ID: "20261215T120000Z-00000000", Reason: recovery.ReasonBeforeGitOp, Action: action, Chosen: []string{"a", "b"}}
		if s := uiSnapshot(recovery.Info{ID: m.ID, Manifest: m, Status: recovery.StatusOK}); !strings.Contains(s.Why, want) {
			t.Errorf("%q: %q", action, s.Why)
		}
	}
}

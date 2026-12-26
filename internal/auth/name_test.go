package auth

import (
	"strings"
	"testing"
)

func TestProjectName(t *testing.T) {
	long := strings.Repeat("a", 80)
	for typed, want := range map[string]string{
		"Student Web": "Student-Web", "छात्र वेब": "", "a.git.GIT": "a", ".git": "", "..": "", "": "",
		"--Shop (final) & v2..": "Shop-final-v2", "My_Shop.Web": "My_Shop.Web", long: long[:50], long[:49] + " b": long[:49],
		"octo/x?visibility=public": "octo-x-visibility-public",
	} {
		if got := ProjectName(typed); got != want {
			t.Errorf("%q: %q, not %q", typed, got, want)
		}
	}
}

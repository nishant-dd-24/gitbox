package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestRemovalWords(t *testing.T) {
	r := &Removal{Repo: "octo/web", Folder: `C:\repos\web`, Editor: "Visual Studio", Copies: 1}
	if got := r.Text(); r.Risky() || !strings.HasPrefix(got, "GitHub has all your work.\nGitbox would delete the folder C:\\repos\\web") ||
		!strings.Contains(got, "1 recovery copy and") || strings.Contains(got, "lost") {
		t.Errorf("nothing to lose: %q", got)
	}
	for i := range 23 {
		r.Only = append(r.Only, fmt.Sprintf("App_Data/%d.mdf (1.0 MB)", i))
	}
	r.Typed, r.Made, r.Branch, r.Copies = []string{"Site.css, as it was on 23 Dec, 14:05 (recovery copy x)"}, []string{".vs", "bin", "obj"}, "gitbox/recovery/00/auto-7", 3
	got := r.Text()
	for _, want := range []string{"on the branch gitbox/recovery/00/auto-7", "would be lost. Copy what you need first:\n  App_Data/0.mdf", "\n  App_Data/19.mdf (1.0 MB)\n  and 3 more\n",
		"never saved in Visual Studio, and would be lost with the recovery copies:\n  Site.css", "3 recovery copies", "includes .vs, bin, obj, which Visual Studio makes again"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if len(r.Only) != 23 || !r.Risky() {
		t.Errorf("%d files, risky %v", len(r.Only), r.Risky())
	}
	if got := r.Removed(); !strings.Contains(got, "octo/web is no longer on this PC. GitHub has your work; what was not uploaded is in the backup on gitbox/recovery/00/auto-7.") {
		t.Errorf("%q", got)
	}
}

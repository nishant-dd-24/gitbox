package fsafetest

import (
	"os"
	"os/exec"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Allow lets every account do what to path, and nothing else.
func Allow(t testing.TB, path string, what fsafe.Access) {
	t.Helper()
	me, err := winsys.UserSID()
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) { t.Helper(); icacls(t, path, args...) }
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	inherit := ""
	if fi.IsDir() {
		inherit = "(OI)(CI)" // and to what is made inside
	}
	run("/reset")
	run("/inheritance:r", "/grant:r", "*"+me+":"+inherit+"F", "*S-1-5-18:"+inherit+"F")
	rights := map[fsafe.Access]string{fsafe.Read: "RX", fsafe.Write: "W", fsafe.Read | fsafe.Write: "M"}[what]
	if rights != "" {
		run("/grant", "*S-1-1-0:"+inherit+rights) // Everyone
	}
}

func icacls(t testing.TB, path string, args ...string) {
	t.Helper()
	if out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %s %v: %v\n%s", path, args, err, out)
	}
}

// DenyWrite stops this account from making files in the folder dir until
// allow is called.
func DenyWrite(t testing.TB, dir string) (allow func()) {
	t.Helper()
	me, err := winsys.UserSID()
	if err != nil {
		t.Fatal(err)
	}
	icacls(t, dir, "/deny", "*"+me+":(WD,AD)")
	denied := true
	allow = func() {
		if denied {
			denied = false
			icacls(t, dir, "/remove:d", "*"+me)
		}
	}
	t.Cleanup(allow)
	return allow
}

// FolderLinks are the ways to make a link to a folder. Only some
// accounts can make a symbolic link; the others skip that test.
var FolderLinks = map[string]func(t testing.TB, target, link string){
	"symbolic link": func(t testing.TB, target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
	},
	"junction": junction,
}

func junction(t testing.TB, target, link string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v\n%s", err, out)
	}
}

// Link makes link lead to target: a symbolic link where the account may
// make one, else a junction for a folder. For a file there is no other
// kind of link, so the test is skipped then.
func Link(t testing.TB, target, link string) {
	t.Helper()
	if os.Symlink(target, link) == nil {
		return
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Skipf("this account cannot make a symbolic link to %s", target)
	}
	junction(t, target, link)
}

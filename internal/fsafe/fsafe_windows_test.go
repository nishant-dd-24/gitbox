package fsafe

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

const (
	users    = "*S-1-5-32-545" // BUILTIN\Users, in any language
	everyone = "*S-1-1-0"
)

func icacls(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %v: %v\n%s", args, err, out)
	}
}

// openFolder is a folder that every account may use.
func openFolder(t *testing.T) string {
	d := t.TempDir()
	icacls(t, d, "/grant", users+":(OI)(CI)F")
	return d
}

func TestOthers(t *testing.T) {
	for _, c := range []struct {
		grant string
		want  Access
	}{
		{"", 0},
		{users + ":R", Read},
		{users + ":RX", Read},
		{users + ":W", Write},
		{users + ":M", Read | Write},
		{everyone + ":F", Read | Write},
		{users + ":(WDAC)", Write},
		{users + ":(D)", Write},
		{users + ":(RA)", 0},          // its size and dates only
		{"*S-1-5-18:F", 0},            // the system
		{"*S-1-5-32-544:F", 0},        // administrators
		{"*S-1-15-2-1:R", Read},       // every packaged app
		{users + ":(OI)(CI)(IO)F", 0}, // only what is made inside
		{"*S-1-3-0:(OI)(CI)(IO)F", 0}, // whoever makes something inside
	} {
		p := filepath.Join(t.TempDir(), "d")
		if err := Mkdir(p); err != nil {
			t.Fatal(err)
		}
		if c.grant != "" {
			icacls(t, p, "/grant", c.grant)
		}
		i, err := Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if i.Others != c.want || !i.Mine {
			t.Errorf("%q: others %b (%s), want %b; mine %v (%s)", c.grant, i.Others, i.Note(), c.want, i.Mine, i.Owner)
		}
	}
}

// What icacls cannot write: accounts that are gone, no list at all, and
// a kind of entry that is not looked into.
func TestOthersFromText(t *testing.T) {
	me, err := winsys.UserSID()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dacl string
		want Access
		mine bool
	}{
		{"O:" + me + "D:P(A;;FA;;;" + me + ")", 0, true},
		{"O:" + me + "D:P(A;;FA;;;" + me + ")(A;;0x1200a9;;;S-1-5-21-1-2-3-1001)", Read, true},
		{"O:" + me + "D:P(A;;FA;;;" + me + ")(A;;WO;;;S-1-5-21-1-2-3-1001)", Write, true},
		{"O:" + me + "D:P(A;;FA;;;" + me + ")(D;;FA;;;WD)(A;;FR;;;BU)", Read, true}, // a denial does not take away
		{"O:" + me + "D:NO_ACCESS_CONTROL", Read | Write, true},
		{"O:" + me + `D:P(A;;FA;;;` + me + `)(XA;;FR;;;BU;(Member_of {SID(BU)}))`, Read, true},
	} {
		p := filepath.Join(t.TempDir(), "d")
		sa, release, err := winsys.Attributes(c.dacl)
		if err != nil {
			t.Fatal(err)
		}
		name, err := syscall.UTF16PtrFromString(p)
		if err != nil {
			t.Fatal(err)
		}
		err = syscall.CreateDirectory(name, sa)
		release()
		if err != nil {
			t.Fatalf("%s: %v", c.dacl, err)
		}
		i, err := Lstat(p)
		if err != nil {
			t.Errorf("%s: %v", c.dacl, err)
			continue
		}
		if i.Others != c.want || i.Mine != c.mine {
			t.Errorf("%s: others %b (%s), want %b; mine %v", c.dacl, i.Others, i.Note(), c.want, i.Mine)
		}
	}
	// Nothing here lets a standard user make a file for another account,
	// so a file of the system's stands for one that is not the user's
	// but trusted.
	if i, err := Stat(os.Getenv("SystemRoot") + `\win.ini`); err != nil || !i.Mine || i.Others != Read {
		t.Errorf("win.ini: %+v, %v", i, err)
	}
}

func TestNoteNamesTheAccount(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d")
	if err := Mkdir(p); err != nil {
		t.Fatal(err)
	}
	icacls(t, p, "/grant", users+":M")
	i, err := Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(i.Note(), "write access for ") || !strings.Contains(i.Note(), `\`) {
		t.Errorf("note %q", i.Note())
	}
	if !strings.Contains(Me(), `\`) {
		t.Errorf("Me() = %q", Me())
	}
}

func TestSystemFoldersAreNotMovable(t *testing.T) {
	for _, p := range []string{`C:\`, `C:\Users`, `C:\Windows`, `C:\Program Files`} {
		who, err := Movable(p)
		if err != nil || len(who) != 0 {
			t.Errorf("%s: %v, %v; want nobody", p, who, err)
		}
	}
	d := t.TempDir()
	if who, err := Movable(d); err != nil || len(who) != 0 {
		t.Errorf("the user's own folder: %v, %v", who, err)
	}
	for _, grant := range []string{":M", ":(D)", ":(DC)", ":(WDAC)", ":(WO)"} {
		d := t.TempDir()
		icacls(t, d, "/grant", users+grant)
		if who, err := Movable(d); err != nil || len(who) != 1 {
			t.Errorf("%s for Users: %v, %v; want one account", grant, who, err)
		}
	}
	d = t.TempDir()
	icacls(t, d, "/grant", users+":(RX,AD)")
	if who, err := Movable(d); err != nil || len(who) != 0 {
		t.Errorf("only making folders: %v, %v; want nobody", who, err)
	}
}

func TestJunctionsAreRefused(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "junction")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	i, err := Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if i.IsDir() {
		t.Error("a junction is described as a plain folder")
	}
	if _, err := Movable(link); err == nil {
		t.Error("Movable accepted a junction")
	}
	if f, err := OpenFile(link, os.O_RDONLY, 0); err == nil {
		f.Close()
		t.Error("a junction was opened as a file")
	}
}

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// tells sends Gitbox's hidden window what Windows would.
func tells(t *testing.T, msg, what uintptr) {
	t.Helper()
	user32 := syscall.NewLazyDLL("user32.dll")
	class, _ := syscall.UTF16PtrFromString(winsys.EventWindow)
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		t.Fatal("Gitbox has no window")
	}
	user32.NewProc("SendMessageW").Call(hwnd, msg, what, 0)
}

// Nobody has to think of signing out on a shared PC.
func TestManagedSignsOut(t *testing.T) {
	const (
		endSession, power, session = 0x16, 0x218, 0x2B1
		lock, suspend, yes         = 7, 4, 1
	)
	l := newLab(t)
	l.teammate("<h1>One</h1>\n")
	p := newPC(t)
	write(t, filepath.Join(p.home, "Roaming", "Gitbox", "config.json"), `{"auth":{"client_id":"Iv1.test","idle_sign_out":"1m"}}`)
	page := filepath.Join(p.home, "ada", "source", "repos", "StudentWeb", "Default.aspx")
	onGitHub := func() string {
		t.Helper()
		refs := strings.Fields(l.git(l.there, "for-each-ref", "--format=%(refname)", "refs/heads/gitbox/"))
		if len(refs) != 1 {
			return strings.Join(refs, " ")
		}
		return l.git(l.there, "show", refs[0]+":Default.aspx")
	}

	// The clock of this PC, and when somebody last touched it.
	var clock, touched atomic.Int64
	real1, real2, real3, real4 := sinceInput, uptime, idleLook, hasPeople
	defer func() { sinceInput, uptime, idleLook, hasPeople = real1, real2, real3, real4 }()
	clock.Store(int64(time.Hour))
	touched.Store(int64(time.Hour))
	uptime = func() time.Duration { return time.Duration(clock.Load()) }
	sinceInput = func() (time.Duration, error) { return time.Duration(clock.Load() - touched.Load()), nil }
	idleLook, hasPeople = 20*time.Millisecond, func() bool { return true }
	pass := func(d time.Duration, touch bool) {
		if clock.Add(int64(d)); touch {
			touched.Store(clock.Load())
		}
		time.Sleep(5 * idleLook)
	}

	for _, c := range []struct {
		name, says, body string
		backup           bool // there is time for one
		do               func()
	}{
		{"lock", "because Windows was locked", "<h1>Two</h1>", true, func() { tells(t, session, lock) }},
		{"idle", "because nobody had used this PC for a minute", "<h1>Three</h1>", true, func() {
			for range 5 { // somebody works in Visual Studio
				pass(30*time.Second, true)
			}
			if l.hub.Revoked() {
				t.Error("signed out while somebody was there")
			}
			pass(40*time.Second, false)
			pass(40*time.Second, false)
		}},
		{"sleep that Windows does not speak of", "because the PC went to sleep", "<h1>Four</h1>", true, func() { pass(time.Hour, true) }},
		{"sleep", "because the PC went to sleep", "<h1>Five</h1>", false, func() { tells(t, power, suspend) }},
	} {
		out, errb, stop := p.open()
		b := browse(t, out.String())
		b.send("/api/backup/signin", "{}", &struct{}{}) // as its button does; the page does not ask by itself
		until(t, "the sign-in", func() bool { return !l.hub.Revoked() && !strings.Contains(b.backup(), "obody is signed in") })
		pass(0, true)
		write(t, page, c.body+"\r\n")
		c.do()
		until(t, c.name+": the page says why", func() bool { return strings.Contains(b.backup(), c.says) })
		if got := b.backup(); strings.Contains(got, "not confirmed") {
			t.Errorf("%s: %s", c.name, got)
		}
		if !l.hub.Revoked() {
			t.Errorf("%s: the sign-in still works", c.name)
		}
		if got := onGitHub(); c.backup && got != c.body {
			t.Errorf("%s: the backup has %q", c.name, got)
		}
		if c.name == "lock" { // and the student is back
			b.post("/api/backup/signin")
			until(t, "signed in again", func() bool { return strings.HasPrefix(b.backup(), "Backed up to GitHub") })
			// They end Gitbox on another computer, and GitHub every
			// sign-in with it. The next backup notices.
			l.hub.EndSignIn()
			write(t, page, "after the end elsewhere\r\n")
			b.post("/api/backup/signout")
			if got := b.backup(); !strings.HasPrefix(got, "You were signed out of GitHub, noticed at ") || !strings.Contains(got, "what came later is only on this PC") {
				t.Errorf("signed out from elsewhere: %s", got)
			}
			b.post("/api/backup/signin")
			until(t, "signed in once more", func() bool { return strings.HasPrefix(b.backup(), "Backed up to GitHub") })
			b.post("/api/backup/signout")
			if got := onGitHub(); got != "after the end elsewhere" {
				t.Errorf("the backup after signing in once more has %q", got)
			}
			if got := b.backup(); !strings.HasPrefix(got, "Gitbox signed out of GitHub at ") || strings.Contains(got, "because") || !l.hub.Revoked() {
				t.Errorf("their own sign-out: %s", got)
			}
		}
		stop()
		if c.backup {
			p.has(c.name+", the end", errb.String(), "GitHub has your work as it was at ", "only on this PC, in ")
		} else {
			p.has(c.name+", the end", errb.String(), "Not uploaded: 1 file", "GitHub had the work in this folder as it was on ", c.says+".")
		}
		if strings.Contains(errb.String(), "signed out on this PC") {
			t.Errorf("%s: signed out twice: %s", c.name, errb)
		}
	}

	// Windows shuts down: there are only seconds.
	out, _, stop := p.open()
	b := browse(t, out.String())
	b.send("/api/backup/signin", "{}", &struct{}{}) // as its button does; the page does not ask by itself
	until(t, "the sign-in", func() bool { return !l.hub.Revoked() && !strings.Contains(b.backup(), "obody is signed in") })
	start := time.Now()
	tells(t, endSession, yes)
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("Windows had to wait %v", d)
	}
	if !l.hub.Revoked() {
		t.Error("the sign-in outlives the shutdown")
	}
	stop() // it has already
}

// The page says that the sign-in is over while the student still looks at
// it, and the terminal says it once.
func TestManagedPageSaysSignedOut(t *testing.T) {
	l := newLab(t)
	l.teammate("<h1>One</h1>\n")
	p := newPC(t)
	p.signsIn()
	for _, c := range []struct{ name, page, terminal string }{
		{"confirmed", "You are signed out of GitHub, and GitHub no longer accepts the sign-in from this PC.", "confirmed; GitHub no longer accepts it"},
		{"no network", "You are signed out: nobody can use your sign-in on this PC any more. GitHub has not confirmed the end of it", "not done"},
	} {
		out, errb, stop := p.open()
		b := browse(t, out.String())
		b.send("/api/backup/signin", "{}", &struct{}{}) // as its button does; the page does not ask by itself
		until(t, "the sign-in", func() bool { return strings.HasPrefix(b.backup(), "Everything you had at ") })
		if c.name == "no network" {
			l.hub.Close()
		}
		// Before the end the page hears the same, and is asked nothing when
		// GitHub has it all.
		if c.name == "no network" {
			write(t, filepath.Join(p.home, "ada", "source", "repos", "StudentWeb", "Default.aspx"), "<h1>Two</h1>\r\n")
		}
		var before struct {
			Ask, Connect, Again bool
			Title               string
			Lines               []struct{ Text string }
		}
		b.send("/api/end", `{"confirm":false}`, &before)
		if off := c.name == "no network"; before.Ask != off || before.Again != off || before.Connect || off && !strings.Contains(before.Title, "only on this PC") {
			t.Errorf("%s: before the end: %+v", c.name, before)
		}
		var said struct{ Last []struct{ Text string } }
		b.send("/api/end", `{"confirm":true}`, &said)
		if n := len(said.Last); n < 2 || !strings.HasPrefix(said.Last[n-1].Text, c.page) {
			t.Errorf("%s: the page says %+v", c.name, said.Last)
		}
		stop()
		if got := errb.String(); strings.Count(got, "signed out on this PC") != 1 || !strings.Contains(got, c.terminal) {
			t.Errorf("%s: the terminal says %s", c.name, got)
		}
	}
}

// Text that is only in Visual Studio's window is named at the end, and
// GitHub does not have "all" then.
func TestManagedEndsWithUnsavedText(t *testing.T) {
	l := newLab(t)
	l.teammate("<h1>One</h1>\n")
	p := newPC(t)
	p.signsIn()
	keep := askEditor
	defer func() { askEditor = keep }()
	askEditor = func(context.Context, *managedSession) app.EditorState {
		return app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "Default.aspx"}}}
	}
	_, errb, stop := p.open()
	stop()
	p.has("nothing else", errb.String(), "GitHub has everything that is saved.", "Not saved in Visual Studio: Default.aspx. Only the recovery copy on this PC has it as you typed it.")
	if strings.Contains(errb.String(), allThere) {
		t.Error(errb)
	}
	var out *syncOut
	out, errb, stop = p.open()
	b := browse(t, out.String())
	b.send("/api/backup/signin", "{}", &struct{}{}) // as its button does; the page does not ask by itself
	until(t, "the sign-in", func() bool { return !l.hub.Revoked() && !strings.Contains(b.backup(), "obody is signed in") })
	write(t, filepath.Join(p.home, "ada", "source", "repos", "StudentWeb", "Default.aspx"), "<h1>Two</h1>\r\n")
	stop()
	p.has("a backup", errb.String(), "Your work is backed up on GitHub as it is now", "Not saved in Visual Studio: Default.aspx. The backup has it as you typed it.")
	askEditor = func(context.Context, *managedSession) app.EditorState {
		return app.EditorState{Name: "Visual Studio", Silent: "a dialog is open"}
	}
	_, errb, stop = p.open()
	stop()
	p.has("no answer", errb.String(), "Gitbox cannot tell whether everything is saved in Visual Studio: a dialog is open.")
}

// A finished project goes from the PC, once GitHub has it and after a yes.
func TestManagedDestroy(t *testing.T) {
	l := newLab(t)
	l.teammate("<h1>One</h1>\n")
	p := newPC(t)
	p.signsIn()
	folder := filepath.Join(p.home, "ada", "source", "repos", "StudentWeb")
	out, _ := p.run(true, "", "--list")
	p.has("the empty list", out, "No projects on this PC yet.")
	_, _, stop := p.open()
	write(t, filepath.Join(folder, "Default.aspx"), "<h1>Two</h1>\r\n")
	stop()
	out, _ = p.run(true, "", "--list")
	p.has("the list", out, "octo/StudentWeb  "+folder, "Last used today at ", " by octo-student.", "Not uploaded: 1 file with changes in no checkpoint. GitHub has a backup from ", "gitbox --destroy")

	out, _ = p.run(true, "", "git", "octo/StudentWeb", "databases")
	p.has("no databases", out, "no database that GitHub would miss")
	write(t, filepath.Join(folder, "App_Data", "Old.bak"), "TAPE, and nothing more")
	out, _ = p.run(true, "", "git", "octo/StudentWeb", "databases")
	p.has("a database", out, "1. Old.bak is the copy of a database, and Old.mdf is not on this PC.", "make-database N")
	// LocalDB itself is tested in internal/managed: with this test's own
	// AppData it would first set up a server.
	_, e := p.run(false, "", "git", "octo/StudentWeb", "copy-database", "2")
	p.has("a wrong number", e, "no database with that number")
	os.Remove(filepath.Join(folder, "App_Data", "Old.bak"))

	write(t, filepath.Join(folder, "App_Data", "Shop.mdf"), strings.Repeat("x", 2048))
	out, e = p.run(false, "n\n", "--destroy", "octo/StudentWeb")
	p.has("what would go", out, "GitHub has all your work. What is not uploaded is in a backup, on the branch gitbox/recovery/", "would be lost. Copy what you need first:\n  App_Data/Shop.mdf (2 KB)", "Remove octo/StudentWeb from this PC, and lose what is listed? [y/N]", "Nothing was removed.")
	p.has("signed out all the same", e, "confirmed; GitHub no longer accepts it")
	if _, err := os.Stat(filepath.Join(folder, "App_Data", "Shop.mdf")); err != nil {
		t.Error(err)
	}
	os.Remove(filepath.Join(folder, "App_Data", "Shop.mdf"))
	_, e = p.run(true, "y\n", "--destroy", folder)
	p.has("removed", e, "octo/StudentWeb is no longer on this PC. GitHub has your work; what was not uploaded is in the backup on gitbox/recovery/")
	for _, dir := range []string{folder, filepath.Join(p.home, "Local", "Gitbox", "managed")} {
		if ents, _ := os.ReadDir(dir); len(ents) != 0 {
			t.Errorf("%s has %v", dir, ents)
		}
	}
	if ents, _ := os.ReadDir(filepath.Dir(folder)); len(ents) != 0 {
		t.Errorf("beside it: %v", ents)
	}
	out, _ = p.run(true, "", "--list")
	p.has("the list at last", out, "No projects on this PC yet.")

	// Without GitHub nobody can tell that it has everything.
	_, _, stop = p.open()
	stop()
	l.hub.Close()
	_, e = p.run(false, "y\n", "--destroy", "octo/StudentWeb")
	p.has("no network", e, "Gitbox cannot reach GitHub.")
	if _, err := os.Stat(filepath.Join(folder, "Default.aspx")); err != nil {
		t.Error(err)
	}
}

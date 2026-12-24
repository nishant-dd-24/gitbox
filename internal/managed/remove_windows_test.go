package managed

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

func there(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

// A finished project leaves nothing behind, and nothing is lost that the
// student has not seen.
func TestRemove(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"StudentWeb.sln": "x\n", "Web/Web.csproj": "x\n", "Web/Default.aspx": "<h1>Shop</h1>\n"})
	o.clone()
	typed := map[string]string{}
	s := o.begin(typed)
	if _, err := s.Leaving(t.Context()); !isStay(err, "Nobody is signed in") {
		t.Errorf("signed out: %v", err)
	}
	o.signIn()
	o.write("Web/Default.aspx", "<h1>Half done</h1>\r\n")
	o.write("Web/App_Data/Shop.mdf", strings.Repeat("x", 3<<20))
	o.write("Web/.env", "PASSWORD=only-a-test\r\n")
	o.write("Web/bin/Web.dll", "x")
	o.write(".vs/state.suo", "x")
	typed["Web/Site.css"] = "h1 {}\r\n"
	if err := s.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	clear(typed) // closed without saving

	l, err := s.Leaving(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Web/.env: it looks like it holds a secret", "Web/App_Data/Shop.mdf (3.0 MB)"}; !slices.Equal(l.Only, want) {
		t.Errorf("only here: %q, want %q", l.Only, want)
	}
	if want := []string{".vs", "Web/bin"}; !slices.Equal(l.Made, want) {
		t.Errorf("made again: %q, want %q", l.Made, want)
	}
	if len(l.Typed) != 1 || !strings.HasPrefix(l.Typed[0], "Web/Site.css, as it was on ") || l.Copies == 0 || !strings.HasPrefix(l.Branch, "gitbox/recovery/"+s.ID) {
		t.Errorf("%+v", l)
	}
	if got := o.at(o.there, "show", l.Branch+":Web/Default.aspx"); got != "<h1>Half done</h1>" {
		t.Errorf("the backup has %q", got)
	}

	// Something changes after the look.
	o.write("Web/App_Data/Shop.mdf", "smaller")
	if err := s.Remove(t.Context(), l); !isStay(err, "has changed since you looked") || !there(o.p.Folder) {
		t.Errorf("a file changed: %v", err)
	}
	if l, err = s.Leaving(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A program has a file open.
	f, err := os.Open(filepath.Join(o.p.Folder, "Web", "Default.aspx"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(t.Context(), l); !isStay(err, "still has the project open") || !there(o.p.Folder) || there(filepath.Join(o.p.Dir(), removing)) {
		t.Errorf("a file is open: %v", err)
	}
	f.Close()
	if err := s.CopyNow(t.Context()); err != nil {
		t.Errorf("the session goes on after that: %v", err)
	}

	// What Visual Studio keeps, of this project and of others.
	local := t.TempDir()
	keep := editorRoot
	editorRoot = func() (string, error) { return local, nil }
	defer func() { editorRoot = keep }()
	copies := map[string]bool{ // whether it goes
		`Web\~AutoRecover.Default.aspx`: true, `Web\Recovered-Dec-24-2026-0129AM.Default.aspx`: true, `StudentWeb\Original-Dec-24-2026-0129AM.Web.csproj`: true,
		`Web\~AutoRecover.Other.cs`: false, `Web\notes.txt`: false, `Another\~AutoRecover.Default.aspx`: false}
	for name := range copies {
		p := filepath.Join(local, name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte("x"), 0o600)
	}
	if err := s.Remove(t.Context(), l); err != nil {
		t.Fatal(err)
	}
	if there(o.p.Folder) || there(o.p.aside()) {
		t.Error("the folder is still there")
	}
	for name, goes := range copies {
		if there(filepath.Join(local, name)) == goes {
			t.Errorf("%s: gone %v, want %v", name, !goes, goes)
		}
	}
	if there(filepath.Join(local, "StudentWeb")) {
		t.Error("an empty folder of copies is left")
	}
	if err := s.CopyNow(t.Context()); err != nil {
		t.Errorf("a copy by the clock: %v", err)
	}
	if err := s.End(t.Context()); err != nil {
		t.Error(err)
	}
	if ents, _ := os.ReadDir(o.root); len(ents) != 0 {
		t.Errorf("left: %v", ents)
	}
	if len(o.notices) != 0 {
		t.Errorf("notices: %q", o.notices)
	}
}

func isStay(err error, what string) bool {
	var s *Stay
	return errors.As(err, &s) && strings.Contains(s.What, what)
}

// Two projects with one name: Visual Studio does not say whose a copy is.
func TestEditorCopiesOfNamesakes(t *testing.T) {
	r := newRig(t)
	r.write("Shop/Shop.csproj", "x")
	r.write("Shop/Default.aspx", "x")
	local := t.TempDir()
	keep := editorRoot
	editorRoot = func() (string, error) { return local, nil }
	defer func() { editorRoot = keep }()
	os.MkdirAll(filepath.Join(local, "shop"), 0o700)
	os.WriteFile(filepath.Join(local, "shop", "~AutoRecover.Default.aspx"), nil, 0o600)
	if got := r.p.editorCopies(); len(got) != 1 {
		t.Errorf("alone: %q", got)
	}
	other, err := Create(t.Context(), filepath.Dir(r.p.Dir()), "octo/other", filepath.Join(t.TempDir(), "other"), "main")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(other.Folder, "Shop.sln"), nil, 0o600)
	if got := r.p.editorCopies(); len(got) != 0 {
		t.Errorf("with a namesake: %q", got)
	}
}

// A removal that a crash cut off is finished, and one that had not moved
// anything is forgotten.
func TestTidy(t *testing.T) {
	r := newRig(t)
	root, begun := filepath.Dir(r.p.Dir()), filepath.Join(r.p.Dir(), removing)
	r.write("a.txt", "x")
	mark := func() {
		if err := os.WriteFile(begun, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mark()
	if Tidy(root); there(begun) || !there(filepath.Join(r.p.Folder, "a.txt")) {
		t.Error("nothing had been moved")
	}
	mark()
	lock, _, err := r.p.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(r.p.Folder, r.p.aside()); err != nil {
		t.Fatal(err)
	}
	if Tidy(root); !there(r.p.aside()) {
		t.Error("another Gitbox is at it")
	}
	lock.Release()
	// Something else has taken the name since.
	if err := os.Rename(r.p.aside(), r.p.aside()+"x"); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(r.p.aside(), 0o700)
	if Tidy(root); !there(r.p.aside()) || !there(r.p.Dir()) {
		t.Error("a folder that Gitbox did not make is gone")
	}
	os.Remove(r.p.aside())
	if err := os.Rename(r.p.aside()+"x", r.p.aside()); err != nil {
		t.Fatal(err)
	}
	if Tidy(root); there(r.p.aside()) || there(r.p.Dir()) {
		t.Error("the removal is not finished")
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Errorf("left: %v", ents)
	}
}

func TestPruneAndStanding(t *testing.T) {
	r := newRig(t)
	for i := range 4 {
		r.write("a.txt", strings.Repeat("x", i+1))
		if _, err := r.copies.Take(t.Context(), recovery.ReasonPeriodic); err != nil {
			t.Fatal(err)
		}
	}
	have := func() int {
		all, err := r.copies.Store.List()
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	before := have()
	keep := keepNewest
	defer func() { keepNewest = keep }()
	r.copies.prune(time.Now().Add(2 * keepCopies))
	if have() != before {
		t.Errorf("the newest go too: %d of %d", have(), before)
	}
	keepNewest = 1
	if r.copies.prune(time.Now()); have() != before {
		t.Errorf("copies of today: %d of %d", have(), before)
	}
	if r.copies.prune(time.Now().Add(2 * keepCopies)); have() != 1 {
		t.Errorf("%d copies are left", have())
	}

	st, err := r.p.Standing(t.Context())
	if err != nil || st.Open || st.Used.IsZero() || !strings.Contains(st.OnlyHere, "1 file") || st.GitHub != nil {
		t.Errorf("%+v %v", st, err)
	}
	at := time.Now().Truncate(time.Second)
	r.p.noteOnGitHub(OnGitHub{Time: at, Account: "ada", Branch: "gitbox/recovery/x"})
	lock, _, err := r.p.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if st, err = r.p.Standing(t.Context()); err != nil || !st.Open || !st.GitHub.Time.Equal(at) {
		t.Errorf("open: %+v %v", st, err)
	}
	lock.Release()
}

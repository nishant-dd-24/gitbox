package managed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
)

// begin opens a session on the project, with backups and no clock. typed
// is what Visual Studio holds unsaved, by path.
func (o *online) begin(typed map[string]string) *Session {
	o.Helper()
	self, _ := os.Executable()
	s, err := o.p.Start(context.Background(), StartOptions{Self: self, GitHub: o.gh, Backup: true, Notice: func(m string) { o.notices = append(o.notices, m) }})
	if err != nil {
		o.Fatal(err)
	}
	o.Cleanup(func() { s.End(context.Background()) })
	s.Copies.Ask = func() *Editors {
		e := &Editors{}
		for name, body := range typed {
			e.Unsaved = append(e.Unsaved, Unsaved{Path: name, Kind: vstudio.KindDocument, Text: text(body), Version: "18.0"})
		}
		return e
	}
	o.run, o.copies = s.Runner, s.Copies
	return s
}

func (o *online) signIn() {
	o.Helper()
	if _, err := o.gh.SignIn(context.Background()); err != nil {
		o.Fatal(err)
	}
}

// round is what happens every few minutes.
func (o *online) round(s *Session) BackupState {
	o.Helper()
	if err := s.CopyNow(context.Background()); err != nil {
		o.Fatal(err)
	}
	if s.Backups.Waiting() {
		err := s.Backups.send(context.Background(), true)
		if errors.Is(err, errAgain) {
			s.Runner.writing.Lock()
			s.gather(context.Background())
			s.Runner.writing.Unlock()
			err = s.Backups.send(context.Background(), true)
		}
		if err != nil {
			o.Fatal(err)
		}
	}
	return s.Backups.State()
}

// onGitHub are the backup branches that GitHub has.
func (o *online) onGitHub() []string {
	o.Helper()
	return strings.Fields(o.at(o.there, "for-each-ref", "--format=%(refname)", recoveryBranches))
}

func (o *online) save(message string, paths ...string) string {
	o.Helper()
	return o.must(gitop.Request{Op: gitop.OpCommit, Message: message, Paths: paths, Identity: ada}).Commit.ID
}

func TestBackup(t *testing.T) {
	o := newOnline(t)
	first := o.teammate("main", map[string]string{"Default.aspx": "<h1>Shop</h1>\n", "Site.css": "h1 {}\n", "old.txt": "x\n"})
	o.clone()
	typed := map[string]string{}
	s := o.begin(typed)
	if err := s.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if o.hub.SignIns() != 0 || s.Backups.State().Account != "" {
		t.Error("a backup asked for a sign-in by itself")
	}
	o.signIn()
	if st := o.round(s); !st.All || st.Account != "octo-student" || len(o.onGitHub()) != 0 {
		t.Errorf("nothing to back up: %+v, %v", st, o.onGitHub())
	}

	// Work of every kind.
	o.write("Default.aspx", "<h1>Web shop</h1>\r\n")
	o.write("App_Code/Basket.cs", "class Basket {}\r\n")
	o.write("große Bilder/ä b.txt", "ü\r\n")
	o.write("App_Data/.env", "PASSWORD=only-a-test\r\n")
	o.write("Web.pfx", "only a test")
	os.Remove(filepath.Join(o.p.Folder, "old.txt"))
	typed["Site.css"] = "h1 { color: red }\r\n/* not saved */\r\n"
	typed["App_Data/secrets.json"] = "{}\r\n"
	st := o.round(s)
	ref := courier.BackupRef(s.ID, 4711)
	if got := o.onGitHub(); !slices.Equal(got, []string{ref}) {
		t.Fatalf("GitHub has %q", got)
	}
	show := func(name string) string { return o.at(o.there, "show", ref+":"+name) }
	if got := show("Default.aspx"); got != "<h1>Web shop</h1>" {
		t.Errorf("Default.aspx is %q", got)
	}
	if got := show("Site.css"); got != "h1 { color: red }\n/* not saved */" {
		t.Errorf("the typing is %q", got)
	}
	if got := o.at(o.there, "-c", "core.quotepath=false", "ls-tree", "-r", "--name-only", ref); got != "App_Code/Basket.cs\nDefault.aspx\nSite.css\ngroße Bilder/ä b.txt" {
		t.Errorf("the backup has %q", got)
	}
	if o.read("Site.css") != "h1 {}\r\n" {
		t.Error("the backup changed the file")
	}
	if !slices.Equal(st.Unsaved, []string{"Site.css"}) || len(st.Left) != 3 || !strings.HasPrefix(st.Left[0], "App_Data/.env: ") || st.All || st.Branch == "" || st.Trouble != "" {
		t.Errorf("state %+v", st)
	}
	msg := o.at(o.there, "log", "-1", "--format=%an <%ae>%n%B", ref)
	if !strings.HasPrefix(msg, "Gitbox recovery <recovery@gitbox.invalid>\nAutomatic backup of octo-student's work [skip ci]\n") {
		t.Errorf("the message is %q", msg)
	}
	says, ok := gitop.ParseBackup(msg)
	if !ok || says.Account != 4711 || says.Branch != "main" || says.Head != first || len(says.Left) != 3 || !slices.Equal(says.Unsaved, []string{"Site.css"}) {
		t.Errorf("it says %+v", says)
	}
	if o.at(o.there, "rev-parse", ref+"^") != first || o.at(o.there, "rev-parse", "main") != first {
		t.Error("the backup is not on top of the checkpoint, or main moved")
	}
	if st := o.must(gitop.Request{Op: gitop.OpStatus}).Status; len(st.Files) != 6 {
		t.Errorf("the project's own state changed: %+v", st.Files)
	}

	// Nothing new makes no new one; a checkpoint does.
	at := o.at(o.there, "rev-parse", ref)
	if o.round(s); o.at(o.there, "rev-parse", ref) != at {
		t.Error("a backup without a change")
	}
	saved := o.save("Shop", "Default.aspx", "App_Code/Basket.cs")
	o.round(s)
	if now := o.at(o.there, "rev-parse", ref); now == at || o.at(o.there, "merge-base", "--is-ancestor", at, now) != "" || o.at(o.there, "merge-base", "--is-ancestor", saved, now) != "" {
		t.Error("the checkpoint is not in the next backup")
	}

	// Once GitHub has everything, there is no backup.
	delete(typed, "Site.css")
	delete(typed, "App_Data/secrets.json")
	o.save("Rest", "große Bilder/ä b.txt", "old.txt")
	o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	st = o.round(s)
	if !st.All || len(o.onGitHub()) != 0 || len(st.Left) != 2 || !strings.HasPrefix(st.Left[1], "Web.pfx: ") {
		t.Errorf("after the upload: %+v, %v", st, o.onGitHub())
	}
	if b := o.must(gitop.Request{Op: gitop.OpBranches}).Branches; len(b.Branches) != 2 {
		t.Errorf("branches: %+v", b.Branches)
	}
	if len(o.notices) != 0 {
		t.Errorf("said %q", o.notices)
	}
}

// A checkpoint that is in a backup is still not uploaded: the next looks
// find nothing to do, and nobody hears that GitHub has everything.
func TestBackupStays(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()
	o.round(s)
	o.write("a.txt", "2\r\n")
	o.save("Second", "a.txt")
	if st := o.round(s); st.All || st.Branch == "" {
		t.Fatalf("a checkpoint: %+v", st)
	}
	ref := courier.BackupRef(s.ID, 4711)
	at := o.at(o.there, "rev-parse", ref)
	look := func(what string) BackupState {
		t.Helper()
		if err := s.CopyNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s.Backups.Waiting() {
			t.Errorf("%s: something is to do again", what)
		}
		if o.at(o.there, "rev-parse", ref) != at {
			t.Errorf("%s: another backup", what)
		}
		return s.Backups.State()
	}
	if st := look("nothing new"); st.All || len(st.Left) != 0 {
		t.Errorf("nothing new: %+v", st)
	}
	// What stays here is said, though the backup is as before.
	o.write(".env", "PASSWORD=only-a-test\r\n")
	if st := look("a secret"); st.All || len(st.Left) != 1 || !strings.HasPrefix(st.Left[0], ".env: ") {
		t.Errorf("a secret: %+v", st)
	}
	os.Remove(filepath.Join(o.p.Folder, ".env"))
	if st := look("without it"); len(st.Left) != 0 {
		t.Errorf("without it: %+v", st)
	}
	if err := s.Finish(t.Context()); err != nil || s.Backups.Waiting() || s.Backups.State().All {
		t.Errorf("the end: %v, %+v", err, s.Backups.State())
	}
}

// A checkpoint that holds a secret stays on this PC, and the files that
// changed since go without it.
func TestBackupKeepsSecretsHere(t *testing.T) {
	o := newOnline(t)
	first := o.teammate("main", map[string]string{"a.txt": "1\n", "server.key": "old, and there already\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()
	o.write("a.txt", "2\r\n")
	o.write("server.key", "NEVER-UPLOAD-1\r\n")
	o.write(".env", "NEVER-UPLOAD-2\r\n")
	o.save("With secrets", "a.txt", ".env", "server.key")
	o.write("b.txt", "new\r\n")
	st := o.round(s)
	ref := courier.BackupRef(s.ID, 4711)
	if got := o.at(o.there, "ls-tree", "-r", "--name-only", ref); got != "a.txt\nb.txt\nserver.key" {
		t.Errorf("the backup has %q", got)
	}
	if o.at(o.there, "show", ref+":server.key") != "old, and there already" || o.at(o.there, "show", ref+":a.txt") != "2" {
		t.Error("other contents than expected")
	}
	for _, id := range strings.Fields(o.at(o.there, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")) {
		if strings.Contains(o.at(o.there, "cat-file", "-p", id), "NEVER-UPLOAD") {
			t.Errorf("object %s with a secret is on GitHub", id)
		}
	}
	if says, _ := gitop.ParseBackup(o.at(o.there, "log", "-1", "--format=%B", ref)); says == nil || says.Head != first {
		t.Errorf("it says %+v", says)
	}
	if st.All || len(st.Left) != 3 || !strings.Contains(strings.Join(st.Left, "\n"), "the newest checkpoints of main: they hold .env") {
		t.Errorf("state %+v", st)
	}
}

// The page says that databases stay on this PC, whatever the student's own
// .gitignore lets through. One that is in a checkpoint already is the team's.
func TestBackupKeepsDatabasesHere(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n", "Team.mdf": "old\n", ".gitignore": "!*.mdf\n!*.ldf\n!*.publishsettings\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()
	for _, n := range []string{"a.txt", "Team.mdf", "Shop.mdf", "Shop_log.LDF", "school.publishsettings"} {
		o.write(n, "new\r\n")
	}
	o.at(o.p.Folder, "--git-dir="+o.p.GitDir(), "--work-tree="+o.p.Folder, "add", "Shop.mdf") // as Visual Studio stages it
	st := o.round(s)
	if got := o.at(o.there, "ls-tree", "-r", "--name-only", courier.BackupRef(s.ID, 4711)); got != ".gitignore\nTeam.mdf\na.txt" {
		t.Errorf("the backup has %q", got)
	}
	if want := []string{"Shop.mdf: databases stay on this PC", "Shop_log.LDF: databases stay on this PC", "school.publishsettings: it looks like it holds a secret"}; !slices.Equal(st.Left, want) {
		t.Errorf("left out: %q", st.Left)
	}
}

// On another PC: the same branches, the same checkpoints, the same files,
// and what was in no checkpoint is in none.
func TestBringBack(t *testing.T) {
	a := newOnline(t)
	a.teammate("main", map[string]string{"Default.aspx": "1\n", "Site.css": "1\n", "gone.txt": "1\n"})
	a.clone()
	s := a.begin(map[string]string{"Site.css": "typed\r\n"})
	a.signIn()
	a.must(gitop.Request{Op: gitop.OpSwitch, Branch: "login", Create: true})
	a.write("Login.aspx", "login\r\n")
	login := a.save("Login page", "Login.aspx")
	a.must(gitop.Request{Op: gitop.OpSwitch, Branch: "main"})
	a.write("Default.aspx", "2\r\n")
	mine := a.save("Second", "Default.aspx")
	a.write("Default.aspx", "3\r\n")
	a.write("neu.txt", "new\r\n")
	os.Remove(filepath.Join(a.p.Folder, "gone.txt"))
	a.round(s)
	// The PC is gone. The same student sits at another one.
	a.gh.Close()

	b := &online{rig: &rig{T: t}, hub: a.hub, there: a.there}
	b.gh = b.github()
	b.clone()
	// Another student's backup is nobody else's business.
	b.at(b.there, "update-ref", courier.BackupRef("00000000000000aa", 99), "main")
	s2 := b.begin(nil)
	b.signIn()
	st := b.round(s2)
	if len(st.Found) != 1 || st.Found[0].Session != s.ID || st.Found[0].Here || st.Found[0].Branch != "main" || !slices.Equal(st.Found[0].Unsaved, []string{"Site.css"}) || !st.All {
		t.Fatalf("found %+v", st)
	}
	req := gitop.Request{Op: gitop.OpBringBack, Rev: st.Found[0].Commit}

	// Not over changes, and not over a file of the student's.
	b.write("Default.aspx", "mine\r\n")
	if _, err := b.do(req); kindOf(err) != gitop.ErrLocalChanges {
		t.Errorf("over changes: %v", err)
	}
	b.write("Default.aspx", "1\r\n")
	b.write("neu.txt", "another\r\n")
	if _, err := b.do(req); kindOf(err) != gitop.ErrInTheWay {
		t.Errorf("over a file: %v", err)
	}
	os.Remove(filepath.Join(b.p.Folder, "neu.txt"))
	if m := b.must(req).Moved; m.Branch != "main" || m.New != mine {
		t.Errorf("brought back: %+v", m)
	}
	want, got := a.must(gitop.Request{Op: gitop.OpStatus}).Status, b.must(gitop.Request{Op: gitop.OpStatus}).Status
	kinds := func(st *gitop.Status) (out []string) {
		for _, f := range st.Files {
			out = append(out, f.Index+f.Worktree+" "+f.Path)
		}
		return out
	}
	if k := kinds(got); !slices.Equal(k, []string{".M Default.aspx", ".M Site.css", ".D gone.txt", "?? neu.txt"}) || got.Head != want.Head || got.Branch != "main" || got.Ahead != 1 {
		t.Errorf("status %q %+v, there it was %q", k, got, kinds(want))
	}
	if b.read("Default.aspx") != "3\r\n" || b.read("Site.css") != "typed\r\n" || b.read("neu.txt") != "new\r\n" {
		t.Error("other contents than there")
	}
	if b.git("rev-parse", "login") != login {
		t.Error("the other branch did not come back")
	}
	if st := b.round(s2); len(st.Found) != 0 || st.All {
		t.Errorf("after bringing it back: %+v", st)
	}
	// The new backup has what the old one had.
	if got := b.onGitHub(); len(got) != 2 || slices.Contains(got, courier.BackupRef(s.ID, 4711)) {
		t.Errorf("GitHub has %q", got)
	}

	// Uploaded, both backups are of no more use.
	b.save("Third", "Default.aspx", "Site.css", "gone.txt", "neu.txt")
	b.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	b.must(gitop.Request{Op: gitop.OpPush, Branch: "login"})
	if st := b.round(s2); !st.All || !slices.Equal(b.onGitHub(), []string{courier.BackupRef("00000000000000aa", 99)}) {
		t.Errorf("at the end: %+v, %q", st, b.onGitHub())
	}
	if len(b.notices) != 0 {
		t.Errorf("said %q", b.notices)
	}
}

// The branch here has gone its own way: the one from the backup comes
// beside it.
func TestBringBackBeside(t *testing.T) {
	a := newOnline(t)
	a.teammate("main", map[string]string{"a.txt": "1\n"})
	a.clone()
	s := a.begin(nil)
	a.signIn()
	a.write("a.txt", "there\r\n")
	there := a.save("There", "a.txt")
	a.round(s)
	a.gh.Close()

	b := &online{rig: &rig{T: t}, hub: a.hub, there: a.there}
	b.gh = b.github()
	b.clone()
	s2 := b.begin(nil)
	b.write("a.txt", "here\r\n")
	here := b.save("Here", "a.txt")
	b.signIn()
	st := b.round(s2)
	if len(st.Found) != 1 || st.All {
		t.Fatalf("found %+v", st)
	}
	if m := b.must(gitop.Request{Op: gitop.OpBringBack, Rev: st.Found[0].Commit}).Moved; m.Branch != "main-2" || m.New != there {
		t.Errorf("%+v", m)
	}
	if b.git("rev-parse", "main") != here || b.read("a.txt") != "there\r\n" {
		t.Error("the branch here changed, or the files did not")
	}
	// Deleted instead of brought back.
	if err := s2.Backups.Forget(t.Context(), s.ID); err != nil || slices.Contains(b.onGitHub(), courier.BackupRef(s.ID, 4711)) {
		t.Errorf("forget: %v, %q", err, b.onGitHub())
	}
}

// Before the first checkpoint, in an empty repository.
func TestBackupBeforeTheFirstCheckpoint(t *testing.T) {
	a := newOnline(t)
	a.clone()
	s := a.begin(nil)
	a.signIn()
	a.write("Default.aspx", "first\r\n")
	a.round(s)
	a.gh.Close()
	b := &online{rig: &rig{T: t}, hub: a.hub, there: a.there}
	b.gh = b.github()
	b.clone()
	s2 := b.begin(nil)
	b.signIn()
	st := b.round(s2)
	if len(st.Found) != 1 {
		t.Fatalf("found %+v", st)
	}
	if m := b.must(gitop.Request{Op: gitop.OpBringBack, Rev: st.Found[0].Commit}).Moved; m.Branch != "main" || m.Old != "" || m.New != "" {
		t.Errorf("%+v", m)
	}
	if got := b.must(gitop.Request{Op: gitop.OpStatus}).Status; got.Head != "" || got.Branch != "main" || len(got.Files) != 1 || got.Files[0].Kind != gitop.KindUntracked || b.read("Default.aspx") != "first\r\n" {
		t.Errorf("%+v", got)
	}
}

// Typing that was never saved is offered from the copy on this PC, however
// the session ended: Windows may have shut down after it. Its backup stays
// until then, and goes once the text is in the file.
func TestTypingLeftBehind(t *testing.T) {
	for _, clean := range []bool{true, false} {
		t.Run(fmt.Sprintf("clean=%v", clean), func(t *testing.T) {
			o := newOnline(t)
			o.teammate("main", map[string]string{"a.txt": "1\n"})
			o.clone()
			s := o.begin(map[string]string{"a.txt": "typed\r\n"})
			o.signIn()
			o.round(s)
			if clean {
				if err := s.End(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else { // as if Gitbox had been ended
				o.gh.Close()
				s.once.Do(func() {})
				s.lock.Release()
			}
			if len(o.onGitHub()) != 1 {
				t.Errorf("clean %v: GitHub has %q", clean, o.onGitHub())
			}
			o.gh = o.github()
			s2 := o.begin(nil)
			o.signIn()
			st := o.round(s2)
			if len(st.Found) != 0 || len(o.onGitHub()) != 1 {
				t.Errorf("the next session: %+v, %q", st, o.onGitHub())
			}
			tp := s2.Typing()
			if tp == nil || !slices.Equal(tp.Files, []string{"a.txt"}) || tp.Session != s.ID {
				t.Fatalf("typing: %+v", tp)
			}
			if err := s2.PutBack(t.Context(), "20260101T000000Z-00000000"); !errors.Is(err, errNoTyping) {
				t.Errorf("another copy: %v", err)
			}
			o.write("b.txt", "work of today\r\n") // what is there stays
			if err := s2.PutBack(t.Context(), tp.Copy); err != nil {
				t.Fatal(err)
			}
			if o.read("a.txt") != "typed\r\n" || o.read("b.txt") != "work of today\r\n" || s2.Typing() != nil {
				t.Errorf("a.txt %q, b.txt %q, still %+v", o.read("a.txt"), o.read("b.txt"), s2.Typing())
			}
			if ents, _ := filepath.Glob(filepath.Join(o.p.Folder, ".gitbox-*")); len(ents) != 0 {
				t.Errorf("left: %q", ents)
			}
			o.save("Typed", "a.txt", "b.txt")
			o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
			if o.round(s2); len(o.onGitHub()) != 0 {
				t.Errorf("the old backup is not wanted any more: %q", o.onGitHub())
			}
			s2.End(t.Context())
			o.gh.Close()
		})
	}
}

// Nothing is offered when its owner has gone on: with the text, with
// another, or by saying so.
func TestTypingThatNobodyMisses(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	leave := func(text string) {
		s := o.begin(map[string]string{"a.txt": text})
		if err := s.End(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	left := func() *Typing {
		t.Helper()
		s := o.begin(nil)
		defer s.End(t.Context())
		if st, err := o.p.Standing(t.Context()); err != nil || !st.Open {
			t.Fatalf("%+v %v", st, err)
		}
		return s.Typing()
	}
	leave("one\r\n")
	if st, err := o.p.Standing(t.Context()); err != nil || st.Typing == nil || st.Typing.Files[0] != "a.txt" {
		t.Errorf("standing: %+v %v", st, err)
	}
	if left() == nil || left() == nil {
		t.Error("offered once only, although nobody has answered")
	}
	o.write("a.txt", "one\r\n")
	if tp := left(); tp != nil {
		t.Errorf("the file has it: %+v", tp)
	}
	leave("two\r\n")
	time.Sleep(20 * time.Millisecond)
	o.write("a.txt", "something else\r\n")
	if tp := left(); tp != nil {
		t.Errorf("the file was saved later: %+v", tp)
	}
	leave("three\r\n")
	s := o.begin(nil)
	if tp := s.Typing(); tp == nil {
		t.Error("three is not offered")
	} else if err := s.LeaveTyping(tp); err != nil || s.Typing() != nil {
		t.Errorf("declined: %v, %+v", err, s.Typing())
	}
	s.End(t.Context())
	if tp := left(); tp != nil {
		t.Errorf("declined, and offered again: %+v", tp)
	}
	leave("four\r\n")
	if tp := left(); tp == nil {
		t.Error("four is not offered")
	}
}

func TestBackupTroubles(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n", "b.txt": "1\n", "c.txt": "1\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()

	// A program keeps two files open.
	o.write("a.txt", "2\r\n")
	o.write("b.txt", "2\r\n")
	openAlone(t, o.write("App_Data/Shop.db", "database"))
	openAlone(t, filepath.Join(o.p.Folder, "b.txt"))
	st := o.round(s)
	ref := courier.BackupRef(s.ID, 4711)
	if len(st.Left) != 2 || !strings.HasPrefix(st.Left[0], "App_Data/Shop.db: another program") || !strings.HasPrefix(st.Left[1], "b.txt: another program") ||
		o.at(o.there, "show", ref+":a.txt") != "2" || o.at(o.there, "show", ref+":b.txt") != "1" {
		t.Errorf("open files: %+v", st)
	}

	// The user wants something: the backup makes way, and is made later.
	o.write("c.txt", "2\r\n")
	if err := s.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	came := make(chan struct{})
	o.hub.Before(func(r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "receive-pack") {
			close(came)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}
	})
	sent := make(chan error, 1)
	go func() { sent <- s.Backups.send(context.Background(), true) }()
	<-came
	o.hub.Before(nil)
	start := time.Now()
	o.must(gitop.Request{Op: gitop.OpFetch})
	if err := <-sent; !errors.Is(err, errYield) || !s.Backups.Waiting() || s.Backups.State().Trouble != "" {
		t.Errorf("the backup says %v after %v, state %+v", err, time.Since(start), s.Backups.State())
	}
	if st = o.round(s); o.at(o.there, "show", ref+":c.txt") != "2" || st.Trouble != "" {
		t.Errorf("made up for: %+v", st)
	}

	// GitHub says no.
	hook := filepath.Join(o.there, "hooks", "pre-receive")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	os.WriteFile(hook, []byte("#!/bin/sh\necho 'GH013: Repository rule violations found' >&2\nexit 1\n"), 0o755)
	o.write("c.txt", "3\r\n")
	s.CopyNow(t.Context())
	if err := s.Backups.send(t.Context(), true); err == nil || !strings.Contains(s.Backups.State().Trouble, "GH013") {
		t.Errorf("refused: %v, %+v", err, s.Backups.State())
	}
	os.Remove(hook)

	// A second repository in the folder.
	os.Mkdir(filepath.Join(o.p.Folder, ".git"), 0o755)
	s.CopyNow(t.Context())
	if tr := s.Backups.State().Trouble; !strings.Contains(tr, ".git") {
		t.Errorf("a second repository: %q", tr)
	}
	os.Remove(filepath.Join(o.p.Folder, ".git"))

	// No network.
	o.hub.Close()
	o.write("c.txt", "4\r\n")
	s.CopyNow(t.Context())
	if err := s.Backups.send(t.Context(), true); err == nil || !strings.Contains(s.Backups.State().Trouble, "cannot reach GitHub") || !s.Backups.Waiting() {
		t.Errorf("no network: %v, %+v", err, s.Backups.State())
	}
	if err := s.End(t.Context()); err != nil {
		t.Errorf("the end: %v", err)
	}
	if all, _ := s.Copies.Store.List(); all[len(all)-1].Manifest.Reason != recovery.ReasonSessionEnd && all[len(all)-1].Manifest.Reason != recovery.ReasonPeriodic {
		t.Errorf("the last copy is %+v", all[len(all)-1].Manifest)
	}
}

// By itself: after a sign-in, after a checkpoint, and at the end.
func TestBackupByItself(t *testing.T) {
	was := backupPause
	backupPause = 50 * time.Millisecond
	t.Cleanup(func() { backupPause = was })
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	self, _ := os.Executable()
	states := make(chan BackupState, 100)
	s, err := o.p.Start(context.Background(), StartOptions{Self: self, Every: time.Hour, GitHub: o.gh, Backup: true, Backed: func(st BackupState) { states <- st }})
	if err != nil {
		t.Fatal(err)
	}
	o.run = s.Runner
	until := func(what string, ok func(BackupState) bool) {
		t.Helper()
		end := time.After(20 * time.Second)
		for {
			select {
			case st := <-states:
				if ok(st) {
					return
				}
			case <-end:
				t.Fatalf("%s: %+v", what, s.Backups.State())
			}
		}
	}
	o.write("b.txt", "2\r\n")
	o.signIn()
	until("after the sign-in", func(st BackupState) bool { return st.Branch != "" && !st.All })
	o.save("b", "b.txt")
	o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	until("after the upload", func(st BackupState) bool { return st.All })
	if len(o.onGitHub()) != 0 {
		t.Errorf("GitHub has %q", o.onGitHub())
	}
	o.write("b.txt", "3\r\n")
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.Backups.State(); st.All || st.Branch == "" || len(o.onGitHub()) != 1 {
		t.Errorf("at the end: %+v, %q", st, o.onGitHub())
	}
	if err := s.End(t.Context()); err != nil {
		t.Error(err)
	}
}

// What others upload is known a few minutes later, and no file changes.
func TestNews(t *testing.T) {
	was, again := newsEvery, newsAgain
	newsEvery, newsAgain = 100*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { newsEvery, newsAgain = was, again })
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n", "b.txt": "1\n"})
	o.clone()
	o.write("a.txt", "mine\r\n")
	self, _ := os.Executable()
	s, err := o.p.Start(context.Background(), StartOptions{Self: self, Every: time.Hour, GitHub: o.gh, Backup: true, Backed: func(BackupState) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.End(context.Background()) })
	o.run = s.Runner
	until := func(what string, ok func(st BackupState) bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(s.Backups.State()); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, s.Backups.State())
			}
		}
	}
	head := o.at(o.p.Folder, "--git-dir="+o.p.GitDir(), "rev-parse", "HEAD")

	// Nobody is signed in: GitHub hears nothing.
	before := len(o.hub.Requests())
	o.teammate("main", map[string]string{"b.txt": "2\n"})
	time.Sleep(400 * time.Millisecond)
	if n := len(o.hub.Requests()); n != before || !s.Backups.State().Checked.IsZero() {
		t.Errorf("%d requests while nobody is signed in: %q", n-before, o.hub.Requests()[before:])
	}

	o.signIn()
	until("news that was there", func(st BackupState) bool { return st.News == 1 && !st.Checked.IsZero() })
	at := s.Backups.State().Checked
	until("nothing new", func(st BackupState) bool { return st.Checked.After(at) })
	if st := s.Backups.State(); st.News != 1 {
		t.Errorf("there was nothing new: %+v", st)
	}
	o.teammate("main", map[string]string{"c.txt": "3\n"})
	until("news that comes", func(st BackupState) bool { return st.News == 2 })
	st := o.must(gitop.Request{Op: gitop.OpStatus}).Status
	if st.Behind != 2 || st.Head != head || len(st.Files) != 1 || o.read("b.txt") != "1\r\n" {
		t.Errorf("the project: %+v, b.txt %q", st, o.read("b.txt"))
	}

	// Without a connection it is as it was, with the time of the last look. The
	// one that was under way may still end well, and on a busy PC that takes a
	// while.
	o.hub.Close()
	var last time.Time
	until("without a connection", func(st BackupState) bool {
		last = st.Checked
		time.Sleep(400 * time.Millisecond)
		return s.Backups.State().Checked.Equal(last)
	})
	if st := s.Backups.State(); st.News != 2 {
		t.Errorf("without a connection: %+v", st)
	}
}

// A look for news makes way for what the user wants, and waits while a
// command changes the project.
func TestNewsMakesWay(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()
	o.teammate("main", map[string]string{"a.txt": "2\n"})
	s.Runner.writing.Lock()
	done := make(chan error, 1)
	go func() { done <- s.Backups.news(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(2 * time.Second):
	}
	if s.Backups.State().News != 0 {
		t.Error("the branches moved under a command")
	}
	s.Runner.writing.Unlock()
	if err := <-done; err != nil || s.Backups.State().News != 1 {
		t.Errorf("%v, %+v", err, s.Backups.State())
	}

	o.teammate("main", map[string]string{"a.txt": "3\n"})
	s.Runner.writing.Lock()
	go func() { done <- s.Backups.news(context.Background()) }()
	time.Sleep(time.Second)
	go func() { time.Sleep(200 * time.Millisecond); s.Runner.writing.Unlock() }()
	if r := o.must(gitop.Request{Op: gitop.OpFetch}); len(r.Branches.Branches) == 0 {
		t.Error("no branches")
	}
	if err := <-done; err != nil && !errors.Is(err, errYield) {
		t.Error(err)
	}
}

package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

// Backups keeps what a session's project has that GitHub has not, saved
// or not, on a branch of GitHub's that is the session's own (WINDOWS.md
// §10, S1 and S2; D-086 r). A backup is made in two steps: a commit from
// the files and the newest recovery copy, while nobody changes them, and
// its upload, which may take as long as it likes.
type Backups struct {
	Project *Project
	Copies  *Copies
	GitHub  *GitHub
	Session string
	// Changed hears of each new State; may be nil.
	Changed func(BackupState)
	// hold waits until nobody changes the project, and keeps it so.
	hold func(context.Context) (release func(), err error)

	mu    sync.Mutex
	state BackupState
	// all: when the files were looked at last, nothing was missing on
	// GitHub, as far as this PC knew. dirty: there is something to do there.
	all, dirty bool
	left       []string          // what no backup would hold, as of then
	fit        map[string]string // checkpoints looked at -> why one stays here, or ""
}

// BackupState is where the backup stands.
type BackupState struct {
	Account string    // who is signed in; "" is nobody
	Time    time.Time // GitHub has the work as it was then; zero: not since this session began
	All     bool      // ... in its ordinary branches, so there is no backup
	Branch  string    // the backup's
	Unsaved []string  // files of which it has what is not saved
	Left    []string  // what is not in it, and why
	Trouble string    // why the last try did not work
	Before  time.Time // GitHub had the work as it was then, before this session; zero: not known
	Found   []FoundBackup
	// Checked is when GitHub was last asked what others uploaded, and News
	// how often there was something: what this PC knows is then another.
	Checked time.Time
	News    int
}

// FoundBackup is an earlier backup of the same student's.
type FoundBackup struct {
	Session string
	Commit  string
	Time    time.Time
	Branch  string
	Unsaved []string
	Left    int
	// Here: it was made in this folder by a session that was cut off. So
	// its files are here, and what was not saved is in a recovery copy.
	Here bool
}

// maxBackupFile: GitHub takes no file of more than 100 MB, and one refused
// file would keep all the others here.
const maxBackupFile = 50 << 20

// State is where the backup stands.
func (b *Backups) State() BackupState {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state
	s.Account = ""
	if g := b.GitHub.Grant(); g != nil {
		s.Account = g.Who.Login
	}
	return s
}

// Waiting is whether there is something to do on GitHub.
func (b *Backups) Waiting() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dirty
}

// todo has the next send ask GitHub, whatever is known.
func (b *Backups) todo() {
	b.mu.Lock()
	b.dirty = true
	b.mu.Unlock()
}

func (b *Backups) update(f func(s *BackupState)) {
	b.mu.Lock()
	f(&b.state)
	b.mu.Unlock()
	if b.Changed != nil {
		b.Changed(b.State())
	}
}

func backupName(session string, account int64) string {
	return session + "/auto-" + strconv.FormatInt(account, 10)
}

// contents is what a backup is made of.
type contents struct {
	tree    string
	base    string   // the checkpoint the files are compared with; "" for none
	parents []string // checkpoints that are not on GitHub, but for those below others
	says    gitop.Backup
	same    bool // the files are as in base, and nothing was left out of it
	ahead   bool // GitHub's branches lack a checkpoint, also if the backup has it
}

// prepare makes a commit of the project as it is, if there is something
// that GitHub does not have. Nobody may change the project meanwhile.
func (b *Backups) prepare(ctx context.Context, who auth.Account) error {
	p := b.Project
	t, err := p.Look()
	if err != nil {
		return err
	}
	if !t.None() {
		return t
	}
	ref := gitop.BackupsMade + backupName(b.Session, who.ID)
	last, err := p.commit(ctx, ref)
	if err != nil {
		return err
	}
	c, err := b.gather(ctx, last)
	if err != nil {
		return err
	}
	lastTree := ""
	if last != "" {
		if lastTree, err = p.rev(ctx, last+"^{tree}"); err != nil {
			return err
		}
	}
	all, left := c.same && !c.ahead, leftOut(&c.says)
	b.mu.Lock()
	b.all, b.dirty, b.left = all, b.dirty || all != b.all, left
	told := all || slices.Equal(b.state.Left, left)
	b.mu.Unlock()
	if all || last != "" && lastTree == c.tree && len(c.parents) == 0 {
		if !told { // what stays here is another, though the backup is as before
			b.update(func(s *BackupState) { s.Left = left })
		}
		return nil
	}
	parents := c.parents
	if last != "" {
		parents = append([]string{last}, parents...)
	}
	// The checkpoint itself may be gone from GitHub one day.
	if c.base != "" && !slices.Contains(parents, c.base) && (last == "" || !p.ancestor(ctx, c.base, last)) {
		parents = append(parents, c.base)
	}
	now := time.Now()
	c.says.Account, c.says.Login = who.ID, who.Login
	args := []string{"commit-tree", c.tree, "-F", "-"}
	for _, id := range parents {
		args = append(args, "-p", id)
	}
	date := strconv.FormatInt(now.Unix(), 10) + now.Format(" -0700")
	out, err := p.feedIn(ctx, []string{
		"GIT_AUTHOR_NAME=" + recovery.Identity.Name, "GIT_AUTHOR_EMAIL=" + recovery.Identity.Email, "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=" + recovery.Identity.Name, "GIT_COMMITTER_EMAIL=" + recovery.Identity.Email, "GIT_COMMITTER_DATE=" + date,
	}, c.says.Message(now), time.Minute, args...)
	if err != nil {
		return err
	}
	if _, err := p.query(ctx, "update-ref", ref, strings.TrimSpace(out), orZero(last)); err != nil {
		return err
	}
	b.mu.Lock()
	b.dirty = true
	b.mu.Unlock()
	return nil
}

// rev is the id that name stands for.
func (p *Project) rev(ctx context.Context, name string) (string, error) {
	out, err := p.query(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", name)
	return strings.TrimSpace(out), err
}

// gather looks at the project. last is the newest backup, or "".
func (b *Backups) gather(ctx context.Context, last string) (*contents, error) {
	p := b.Project
	c := &contents{says: gitop.Backup{Others: map[string]string{}, Left: map[string]string{}}}
	head, _ := p.rev(ctx, "HEAD^{commit}") // "" before the first checkpoint
	if out, err := p.query(ctx, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		c.says.Branch, _ = strings.CutPrefix(strings.TrimSpace(out), "refs/heads/")
	}
	out, err := p.query(ctx, "for-each-ref", "--format=%(objectname) %(refname:lstrip=2)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	names := map[string][]string{} // commit -> branches
	if head != "" {
		names[head] = nil
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, name, ok := strings.Cut(l, " "); ok {
			names[id] = append(names[id], name)
		}
	}
	tips := slices.Sorted(maps.Keys(names))

	// Which checkpoints are not on GitHub, and may they go there?
	only, err := p.onlyHere(ctx, tips, "")
	if err != nil {
		return nil, err
	}
	var fit []string
	base := head
	for _, id := range tips {
		if !only.has[id] {
			continue
		}
		why, err := b.secrets(ctx, id)
		if err != nil {
			return nil, err
		}
		if why == "" {
			fit = append(fit, id)
			for _, n := range names[id] {
				if n != c.says.Branch {
					c.says.Others[n] = id
				}
			}
			continue
		}
		what := "the newest checkpoints of " + strings.Join(names[id], ", ")
		if len(names[id]) == 0 {
			what = "the newest checkpoints"
		}
		c.says.Left[what] = "they hold " + why
		if id == head {
			// The files are then compared with the newest checkpoint below
			// it that GitHub has.
			if base, err = p.pushedBelow(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	c.base, c.says.Head, c.ahead = base, base, len(only.has) > 0
	if len(fit) > 0 {
		left := only
		if last != "" {
			if left, err = p.onlyHere(ctx, fit, last); err != nil {
				return nil, err
			}
		}
		for _, id := range fit {
			if left.has[id] && !left.below[id] {
				c.parents = append(c.parents, id)
			}
		}
	}
	if err := b.files(ctx, c, base == head); err != nil {
		return nil, err
	}
	return c, nil
}

// checkpoints are commits of one question: has those that are among them,
// and below those that are a parent of one.
type checkpoints struct{ has, below map[string]bool }

// onlyHere are the commits of tips and below that GitHub does not have, as
// far as this PC knows, and neither does the backup last.
func (p *Project) onlyHere(ctx context.Context, tips []string, last string) (*checkpoints, error) {
	c := &checkpoints{map[string]bool{}, map[string]bool{}}
	if len(tips) == 0 {
		return c, nil
	}
	in := strings.Join(tips, "\n") + "\n"
	if last != "" {
		in += "^" + last + "\n"
	}
	out, err := p.feed(ctx, in, time.Minute, "rev-list", "--parents", "--stdin", "--not", "--remotes=origin")
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(out, "\n") {
		for i, id := range strings.Fields(l) {
			if i == 0 {
				c.has[id] = true
			} else {
				c.below[id] = true
			}
		}
	}
	return c, nil
}

// pushedBelow is the newest checkpoint below id that GitHub has, or "".
func (p *Project) pushedBelow(ctx context.Context, id string) (string, error) {
	out, err := p.query(ctx, "rev-list", "--first-parent", "--boundary", id, "--not", "--remotes=origin")
	if err != nil {
		return "", err
	}
	for _, l := range strings.Fields(out) {
		if below, ok := strings.CutPrefix(l, "-"); ok {
			return below, nil
		}
	}
	return "", nil
}

// secrets is what looks like a secret among what the checkpoint id would
// bring to GitHub, or "". Uploading it is for the student to decide.
func (b *Backups) secrets(ctx context.Context, id string) (string, error) {
	if why, ok := b.fit[id]; ok {
		return why, nil
	}
	out, err := b.Project.query(ctx, "rev-list", "--objects", id, "--not", "--remotes=origin")
	if err != nil {
		return "", err
	}
	why := ""
	for _, l := range strings.Split(out, "\n") {
		if _, name, ok := strings.Cut(l, " "); ok && name != "" && recovery.Sensitive(name) {
			why = name + ", which looks like it holds a secret"
			break
		}
	}
	if b.fit == nil {
		b.fit = map[string]string{}
	}
	b.fit[id] = why
	return why, nil
}

// files makes the tree of the files as they are, with what the newest
// recovery copy has from the editor. It works in an index of its own.
func (b *Backups) files(ctx context.Context, c *contents, whole bool) error {
	p := b.Project
	index := filepath.Join(p.dir, "backup-index")
	defer os.Remove(index)
	os.Remove(index + ".lock") // left by a crash
	os.Remove(index)
	if err := copyIndex(filepath.Join(p.GitDir(), "index"), index); err != nil {
		return err
	}
	env := []string{"GIT_INDEX_FILE=" + index, "GIT_LITERAL_PATHSPECS=1"}
	git := func(in string, args ...string) (string, error) { return p.feedIn(ctx, env, in, transferLimit, args...) }

	stays := map[string]bool{}
	why := func(name string, isNew bool) string {
		switch {
		case isNew && slices.Contains([]string{".mdf", ".ldf", ".ndf"}, strings.ToLower(path.Ext(name))):
			return "databases stay on this PC" // whatever a .gitignore lets through
		case recovery.Sensitive(name):
			return "it looks like it holds a secret"
		case !holds(name):
			return "Git does not take its name"
		}
		if fi, err := os.Lstat(filepath.Join(p.Folder, filepath.FromSlash(name))); err == nil && fi.Size() > maxBackupFile {
			return fmt.Sprintf("it is larger than %d MB", maxBackupFile>>20)
		}
		return ""
	}
	unread := map[string]bool{}
	for try := 1; ; try++ {
		out, err := git("", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=all")
		if err != nil {
			return err
		}
		var add []string
		fresh := map[string]bool{}
		for _, e := range strings.Split(out, "\x00") {
			if len(e) < 4 {
				continue
			}
			name := e[3:]
			if w := why(name, strings.ContainsAny(e[:2], "?A")); w != "" {
				c.says.Left[name], stays[name] = w, true
				continue
			}
			add = append(add, name)
			fresh[name] = e[:2] == "??"
		}
		if len(add) == 0 {
			break
		}
		_, err = git(strings.Join(add, "\x00"), "add", "--ignore-errors", "--pathspec-from-file=-", "--pathspec-file-nul")
		var exit *exec.ExitError
		if err == nil {
			break
		}
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			if try < 3 {
				continue // such as a file that was deleted just now
			}
			return err
		}
		// Git has done all but the files it could not read.
		still, err := git("", "diff-files", "--name-only", "-z")
		if err != nil {
			return err
		}
		have, err := git("", "ls-files", "-z")
		if err != nil {
			return err
		}
		in := map[string]bool{}
		for _, n := range strings.Split(have, "\x00") {
			in[n] = true
		}
		for _, n := range strings.Split(still, "\x00") {
			if _, asked := fresh[n]; asked {
				unread[n] = true
			}
		}
		for n, isNew := range fresh {
			if isNew && !in[n] {
				unread[n] = true
			}
		}
		break
	}

	// What stays here is in the backup as the checkpoint has it.
	compare := c.base
	if compare == "" {
		compare = emptyTree
	}
	out, err := git("", "diff-index", "--cached", "--raw", "-z", "--no-renames", "--no-abbrev", compare)
	if err != nil {
		return err
	}
	var lines strings.Builder
	f := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		// :100644 100644 OLD NEW M
		m, name := strings.Fields(strings.TrimPrefix(f[i], ":")), f[i+1]
		if len(m) != 5 {
			return errors.New("git diff-index gave an unexpected line")
		}
		if !stays[name] {
			w := why(name, false)
			if w == "" {
				continue
			}
			c.says.Left[name], stays[name] = w, true
		}
		if m[0] == "000000" {
			fmt.Fprintf(&lines, "0 %s\t%s\x00", orZero(""), name)
		} else {
			fmt.Fprintf(&lines, "%s %s\t%s\x00", m[0], m[2], name)
		}
	}

	// What the editor holds goes in the place of what is on the disk.
	if newest := b.Copies.newest(); newest != nil {
		for i := range newest.Files {
			e := &newest.Files[i]
			if !e.Unsaved || e.Type != "file" {
				continue
			}
			if w := why(e.Path, stays[e.Path]); w != "" {
				c.says.Left[e.Path] = w
				continue
			}
			text, ok, err := b.Copies.Store.ReadBlob(e, e.Size)
			if err != nil || !ok {
				return fmt.Errorf("the recovery copy of %s cannot be read: %w", e.Path, err)
			}
			id, err := p.typedBlob(ctx, e.Path, text)
			if err != nil {
				return err
			}
			mode := "100644"
			if at, err := git("", "ls-files", "--stage", "-z", "--", e.Path); err == nil && strings.HasPrefix(at, "100755 ") {
				mode = "100755"
			}
			fmt.Fprintf(&lines, "%s %s\t%s\x00", mode, id, e.Path)
			c.says.Unsaved = append(c.says.Unsaved, e.Path)
			delete(unread, e.Path)
		}
		if newest.NoTyping != "" {
			c.says.Left["what is not saved in Visual Studio"] = "it may be incomplete: " + newest.NoTyping
		}
	}
	for n := range unread {
		c.says.Left[n] = "another program has it open"
	}
	if lines.Len() > 0 {
		if _, err := git(lines.String(), "update-index", "-z", "--index-info"); err != nil {
			return err
		}
	}
	if out, err = git("", "write-tree"); err != nil {
		return err
	}
	c.tree = strings.TrimSpace(out)
	was := emptyTree
	if c.base != "" {
		if was, err = p.rev(ctx, c.base+"^{tree}"); err != nil {
			return err
		}
	}
	c.same = whole && c.tree == was
	return nil
}

// copyIndex copies Git's index, if there is one, with its time: a file as
// new as the index may have changed since, and Git then reads it again.
func copyIndex(from, to string) error {
	fi, err := os.Stat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := writeNew(to, b); err != nil {
		return err
	}
	return os.Chtimes(to, fi.ModTime(), fi.ModTime())
}

// typedBlob stores text as Git would store the file name with it.
func (p *Project) typedBlob(ctx context.Context, name string, text []byte) (string, error) {
	args := []string{"hash-object", "-w", "--stdin", "--path=" + name}
	if len(text) == 0 { // feed takes no empty input
		args = []string{"hash-object", "-w", "--no-filters", "--", os.DevNull}
	}
	out, err := p.feed(ctx, string(text), time.Minute, args...)
	return strings.TrimSpace(out), err
}

const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// send brings GitHub to where the project is: it uploads what prepare
// made, or takes the backup away once GitHub has everything without it.
// It also looks for earlier backups. give is whether it makes way for
// what the user wants.
func (b *Backups) send(ctx context.Context, give bool) error {
	b.mu.Lock()
	all, at, left := b.all, time.Now(), b.left
	b.dirty = false
	b.mu.Unlock()
	err := b.GitHub.quietly(ctx, give, func(ctx context.Context, c *courier.Client, who auth.Account) error {
		there, err := listRefs(ctx, c, pushService)
		if err != nil {
			return err
		}
		if err := b.look(ctx, c, who, there); err != nil {
			return err
		}
		if all {
			if all, err = b.takeAway(ctx, c, who, there); err != nil {
				return err
			}
			if !all {
				// GitHub has less than this PC thought.
				if _, err := b.Project.fetch(ctx, b.GitHub, c, b.hold); err != nil {
					return err
				}
				return errAgain
			}
			b.Project.noteOnGitHub(OnGitHub{Time: at, Account: who.Login})
			b.update(func(s *BackupState) {
				s.Time, s.All, s.Branch, s.Unsaved, s.Left, s.Trouble = at, true, "", nil, left, ""
			})
			return nil
		}
		err = b.upload(ctx, c, who, there)
		// An upload that was broken off can still have arrived, just now.
		if e := (*gitop.Error)(nil); errors.As(err, &e) && e.Kind == gitop.ErrRejected {
			return errAgain
		}
		return err
	})
	if err != nil {
		b.mu.Lock()
		b.dirty = true
		b.mu.Unlock()
	}
	if err != nil && !errors.Is(err, errYield) && !errors.Is(err, ErrLater) && !errors.Is(err, errAgain) && ctx.Err() == nil {
		b.trouble(err)
	}
	return err
}

// news asks GitHub what others uploaded, and brings what this PC needs to
// tell of it. The project's files and its own branches stay as they are.
func (b *Backups) news(ctx context.Context) error {
	p, moved := b.Project, false
	err := b.GitHub.quietly(ctx, true, func(ctx context.Context, c *courier.Client, _ auth.Account) error {
		was, err := p.tracked(ctx)
		if err != nil {
			return err
		}
		if _, err := p.fetch(ctx, b.GitHub, c, b.hold); err != nil {
			return err
		}
		is, err := p.tracked(ctx)
		moved = err == nil && !maps.Equal(was, is)
		return err
	})
	if err != nil {
		return err
	}
	b.update(func(s *BackupState) {
		if s.Checked = time.Now(); moved {
			s.News++
		}
	})
	return nil
}

// errAgain: the files must be looked at again first.
var errAgain = errors.New("GitHub has changed; the backup is made again")

// trouble is what the user hears of a backup that did not work.
func (b *Backups) trouble(err error) {
	said := err.Error()
	var plain interface {
		Plain() (what, safe, next string)
	}
	if errors.As(b.GitHub.Explain(err), &plain) {
		what, _, _ := plain.Plain()
		// Without a connection there is nothing more to know. Else GitHub's
		// own words are why.
		if said = what; !courier.IsProblem(err, courier.Offline) {
			said = strings.TrimSuffix(what, ".") + " (" + err.Error() + ")."
		}
	}
	b.update(func(s *BackupState) { s.Trouble = said })
}

// backupPush is a courier that may change one backup branch.
type backupPush struct {
	*courier.Client
	allow courier.Backup
}

func (l backupPush) Git(ctx context.Context, r courier.GitRequest, body io.Reader, out io.Writer) error {
	r.Backup = &l.allow
	return l.Client.Git(ctx, r, body, out)
}

// change moves the backup branch of a session from old to id, or deletes
// it when id is "".
func (b *Backups) change(ctx context.Context, c *courier.Client, who auth.Account, there *refList, session, old, id string) error {
	ref := courier.BackupRef(session, who.ID)
	spec := ":" + ref
	if id != "" {
		spec = gitop.BackupsMade + backupName(session, who.ID) + ":" + ref
	}
	out, said, err := b.Project.relay(ctx, backupPush{c, courier.Backup{Session: session, Old: orZero(old), New: orZero(id)}}, pushService, there, []string{spec}, nil,
		"send-pack", "--stateless-rpc", "--helper-status", "--thin", "--no-progress", "--stdin", "https://github.com/"+b.Project.Repo+".git")
	return uploaded(out, said, ref, err)
}

func (b *Backups) upload(ctx context.Context, c *courier.Client, who auth.Account, there *refList) error {
	p, name := b.Project, backupName(b.Session, who.ID)
	id, err := p.commit(ctx, gitop.BackupsMade+name)
	if err != nil || id == "" {
		return err
	}
	ref := courier.BackupRef(b.Session, who.ID)
	old := there.refs[ref]
	if old != id {
		if old != "" && !p.ancestor(ctx, old, id) {
			return errors.New("somebody else changed the branch " + strings.TrimPrefix(ref, "refs/heads/"))
		}
		if err := b.change(ctx, c, who, there, b.Session, old, id); err != nil {
			return err
		}
	}
	says, at, err := p.backupAt(ctx, id)
	if err != nil {
		return err
	}
	// It has all that is in the folder, and so what earlier ones had.
	if err := b.clear(ctx, c, who, there, func(says *gitop.Backup, brought, own bool) bool { return brought && !own }); err != nil {
		return err
	}
	p.noteOnGitHub(OnGitHub{Time: at, Account: who.Login, Branch: strings.TrimPrefix(ref, "refs/heads/")})
	b.update(func(s *BackupState) {
		s.Time, s.All, s.Branch, s.Trouble = at, false, strings.TrimPrefix(ref, "refs/heads/"), ""
		s.Unsaved, s.Left = says.Unsaved, leftOut(says)
	})
	return nil
}

func leftOut(b *gitop.Backup) []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(b.Left)) {
		out = append(out, n+": "+b.Left[n])
	}
	return out
}

// backupAt reads what a backup says about itself, and when it was made.
func (p *Project) backupAt(ctx context.Context, id string) (*gitop.Backup, time.Time, error) {
	out, err := p.query(ctx, "show", "--no-patch", "--format=%ct%n%B", id)
	if err != nil {
		return nil, time.Time{}, err
	}
	when, msg, _ := strings.Cut(out, "\n")
	sec, err := strconv.ParseInt(when, 10, 64)
	b, ok := gitop.ParseBackup(msg)
	if err != nil || !ok {
		return nil, time.Time{}, errors.New(id + " is not a backup of Gitbox's")
	}
	return b, time.Unix(sec, 0), nil
}

// takeAway deletes the backups that are no use any more, if GitHub really
// has every checkpoint that is here: this session's, and earlier ones of
// this folder, unless they hold typing that was never saved.
func (b *Backups) takeAway(ctx context.Context, c *courier.Client, who auth.Account, there *refList) (all bool, err error) {
	p := b.Project
	in, err := p.query(ctx, "for-each-ref", "--format=%(objectname)", "refs/heads/")
	if err != nil {
		return false, err
	}
	if head, err := p.rev(ctx, "HEAD^{commit}"); err == nil {
		in += head + "\n"
	}
	for _, ref := range there.order {
		if strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, recoveryBranches) {
			in += "^" + there.refs[ref] + "\n"
		}
	}
	missing, err := p.feed(ctx, in, time.Minute, "rev-list", "--ignore-missing", "--max-count=1", "--stdin")
	if err != nil || strings.TrimSpace(missing) != "" {
		return false, err
	}
	// One with typing that was never saved is offered (look) instead.
	return true, b.clear(ctx, c, who, there, func(says *gitop.Backup, brought, own bool) bool {
		return own || brought || len(says.Unsaved) == 0
	})
}

// clear deletes the backups of who that this folder knows and that are of
// no more use, on GitHub and here.
func (b *Backups) clear(ctx context.Context, c *courier.Client, who auth.Account, there *refList, useless func(says *gitop.Backup, brought, own bool) bool) error {
	p := b.Project
	made, err := p.backups(ctx, gitop.BackupsMade)
	if err != nil {
		return err
	}
	brought, err := p.backups(ctx, gitop.BackupsBrought)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(made)) {
		session, account, ok := courier.ParseBackupRef(recoveryBranches + name)
		if !ok || account != who.ID {
			continue
		}
		says, _, err := p.backupAt(ctx, made[name])
		if err != nil {
			return err
		}
		if !useless(says, brought[name] != "", session == b.Session) {
			continue
		}
		if old := there.refs[recoveryBranches+name]; old != "" && p.ancestor(ctx, old, made[name]) {
			if err := b.change(ctx, c, who, there, session, old, ""); err != nil {
				return err
			}
		}
		if err := p.dropBackup(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// settle notes, when the session ends in good order, that its backup holds
// nothing that this folder has not: a later session need not offer it.
// Typing that is still unsaved in the editor may yet be lost.
func (b *Backups) settle(ctx context.Context) error {
	made, err := b.Project.backups(ctx, gitop.BackupsMade+b.Session+"/")
	for name, id := range made {
		if says, _, e := b.Project.backupAt(ctx, id); e == nil && len(says.Unsaved) > 0 {
			continue
		}
		if _, e := b.Project.query(ctx, "update-ref", gitop.BackupsBrought+b.Session+"/"+name, id); err == nil {
			err = e
		}
	}
	return err
}

// dropBackup forgets the backup name on this PC.
func (p *Project) dropBackup(ctx context.Context, name string) error {
	for _, under := range []string{gitop.BackupsMade, gitop.BackupsFound, gitop.BackupsBrought} {
		if _, err := p.query(ctx, "update-ref", "-d", under+name); err != nil {
			return err
		}
	}
	return nil
}

// backups are the ones this PC knows under a prefix: name -> commit.
func (p *Project) backups(ctx context.Context, under string) (map[string]string, error) {
	out, err := p.query(ctx, "for-each-ref", "--format=%(objectname) %(refname)", under)
	if err != nil {
		return nil, err
	}
	all := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, ref, ok := strings.Cut(l, " "); ok {
			all[strings.TrimPrefix(ref, under)] = id
		}
	}
	return all, nil
}

// mostFound is how many earlier backups are brought here to look at.
const mostFound = 20

// look finds the earlier backups of who. Those of others are left alone.
func (b *Backups) look(ctx context.Context, c *courier.Client, who auth.Account, there *refList) error {
	p := b.Project
	made, err := p.backups(ctx, gitop.BackupsMade)
	if err != nil {
		return err
	}
	found, err := p.backups(ctx, gitop.BackupsFound)
	if err != nil {
		return err
	}
	brought, err := p.backups(ctx, gitop.BackupsBrought)
	if err != nil {
		return err
	}
	var names, lines []string
	for _, ref := range there.order {
		session, account, ok := courier.ParseBackupRef(ref)
		if !ok || account != who.ID || session == b.Session {
			continue
		}
		name, id := strings.TrimPrefix(ref, recoveryBranches), there.refs[ref]
		if made[name] != "" && brought[name] != "" {
			continue // the project has it, or its session ended in good order
		}
		if len(names) == mostFound {
			break
		}
		names = append(names, name)
		if made[name] == "" && found[name] != id {
			lines = append(lines, id+" "+ref)
		}
	}
	if len(lines) > 0 {
		// The other service has a list of its own.
		get, err := listRefs(ctx, c, fetchService)
		if err != nil {
			return err
		}
		if _, _, err := p.relay(ctx, c, fetchService, get, lines, nil,
			"fetch-pack", "--stateless-rpc", "--stdin", "--thin", "--no-progress", "https://github.com/"+p.Repo+".git"); err != nil {
			return err
		}
		for _, l := range lines {
			id, ref, _ := strings.Cut(l, " ")
			if _, err := p.feed(ctx, id+"\n", transferLimit, "rev-list", "--objects", "--stdin", "--not", "--all", "--quiet"); err != nil {
				return fmt.Errorf("a backup did not arrive whole: %w", err)
			}
			if _, err := p.query(ctx, "update-ref", gitop.BackupsFound+strings.TrimPrefix(ref, recoveryBranches), id); err != nil {
				return err
			}
		}
	}
	// What is gone from GitHub is not offered any more.
	for name := range found {
		if there.refs[recoveryBranches+name] == "" {
			if _, err := p.query(ctx, "update-ref", "-d", gitop.BackupsFound+name); err != nil {
				return err
			}
		}
	}
	var all []FoundBackup
	left, known, err := p.typings(b.Copies.Store, b.Session)
	if err != nil {
		return err
	}
	for _, name := range names {
		id, here := there.refs[recoveryBranches+name], made[name] != ""
		if here {
			id = made[name]
		}
		says, at, err := p.backupAt(ctx, id)
		if err != nil {
			continue // not one of Gitbox's
		}
		if here && len(says.Unsaved) == 0 {
			continue // everything in it is in the folder
		}
		session, _, _ := strings.Cut(name, "/")
		if here && known[session] {
			// The recovery copy on this PC has the same typing (Typing),
			// unless it is in the files by now or nobody wants it.
			if !slices.ContainsFunc(left, func(t Typing) bool { return t.Session == session }) {
				if _, err := p.query(ctx, "update-ref", gitop.BackupsBrought+name, id); err != nil {
					return err
				}
			}
			continue
		}
		all = append(all, FoundBackup{Session: session, Commit: id, Time: at, Branch: says.Branch, Unsaved: says.Unsaved, Left: len(says.Left), Here: here})
	}
	slices.SortFunc(all, func(x, y FoundBackup) int { return y.Time.Compare(x.Time) })
	b.update(func(s *BackupState) { s.Found = all })
	return nil
}

// Forget deletes an earlier backup on GitHub.
func (b *Backups) Forget(ctx context.Context, session string) error {
	err := b.GitHub.with(ctx, true, func(ctx context.Context, c *courier.Client) error {
		who := b.GitHub.Grant().Who
		there, err := listRefs(ctx, c, pushService)
		if err != nil {
			return err
		}
		if session == b.Session {
			return errors.New("that is the backup of this session")
		}
		if old := there.refs[courier.BackupRef(session, who.ID)]; old != "" {
			if err := b.change(ctx, c, who, there, session, old, ""); err != nil {
				return err
			}
		}
		return b.Project.dropBackup(ctx, backupName(session, who.ID))
	})
	if err != nil {
		return b.GitHub.Explain(err)
	}
	b.Brought(session)
	return nil
}

// Look asks GitHub for earlier backups at once.
func (b *Backups) Look(ctx context.Context) error {
	err := b.GitHub.with(ctx, true, func(ctx context.Context, c *courier.Client) error {
		there, err := listRefs(ctx, c, pushService)
		if err != nil {
			return err
		}
		return b.look(ctx, c, b.GitHub.Grant().Who, there)
	})
	if err != nil {
		return b.GitHub.Explain(err)
	}
	return nil
}

// Brought hears that an earlier backup is in the project now, or gone.
func (b *Backups) Brought(session string) {
	b.update(func(s *BackupState) {
		s.Found = slices.DeleteFunc(slices.Clone(s.Found), func(f FoundBackup) bool { return f.Session == session })
	})
}

// OnlyHere says what of the project GitHub does not have, in words, or ""
// when it has everything. It asks nobody but Git.
func (p *Project) OnlyHere(ctx context.Context) (string, error) {
	out, err := p.query(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return "", err
	}
	files := strings.Count(out, "\x00")
	tips, err := p.query(ctx, "rev-list", "--count", "--branches", "--not", "--remotes=origin")
	if err != nil {
		return "", err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(tips))
	var what []string
	if files > 0 {
		what = append(what, some1(files, "file")+" with changes in no checkpoint")
	}
	if n > 0 {
		what = append(what, some1(n, "checkpoint")+" not uploaded")
	}
	return strings.Join(what, " and "), nil
}

func some1(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

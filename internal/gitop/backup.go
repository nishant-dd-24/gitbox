package gitop

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An automatic backup (WINDOWS.md §10, S1; D-086 r) is a commit of the
// project's files as they were, on top of the checkpoints that are not on
// GitHub. Its message says what it was made from, so that OpBringBack can
// put a project on another PC in that state.

// Where a project keeps the backups that it knows, each under
// SESSION/auto-ACCOUNT.
const (
	BackupsMade    = "refs/gitbox/backup/"  // made here, or brought back here
	BackupsFound   = "refs/gitbox/found/"   // on GitHub, made on another PC or in another folder
	BackupsBrought = "refs/gitbox/brought/" // brought back here
)

// Backup is what the message of a backup says.
type Backup struct {
	Account int64
	Login   string
	Branch  string // the branch that was checked out; "" if none was
	Head    string // the checkpoint the files were changed from; "" before the first
	// Others are the other branches with checkpoints that were not on
	// GitHub, by name.
	Others map[string]string
	// Unsaved are the files that hold what an editor had not saved, and
	// Left what is not in the backup, by path or name, with the reason.
	Unsaved []string
	Left    map[string]string
}

const (
	backupMark = "Gitbox-Backup: "
	mostNamed  = 40 // files named in a message
)

// Message is the backup's commit message. [skip ci] keeps GitHub Actions
// from running for it.
func (b *Backup) Message(at time.Time) string {
	var m strings.Builder
	fmt.Fprintf(&m, "Automatic backup of %s's work [skip ci]\n\n", b.Login)
	fmt.Fprintf(&m, "Gitbox made this from the project's files as they were on %s.\n", at.Format("2 January 2006 at 15:04 (UTC-07:00)"))
	m.WriteString("It is no checkpoint: the work may be half done. Gitbox deletes this branch\nonce everything in it is on GitHub otherwise.\n\n")
	fmt.Fprintf(&m, "%s1\nGitbox-Account: %d %s\n", backupMark, b.Account, b.Login)
	if b.Branch != "" {
		fmt.Fprintf(&m, "Gitbox-Branch: %s\n", b.Branch)
	}
	if b.Head != "" {
		fmt.Fprintf(&m, "Gitbox-Head: %s\n", b.Head)
	}
	named := func(key string, names []string, line func(string) string) {
		slices.Sort(names)
		for i, n := range names {
			if i == mostNamed {
				fmt.Fprintf(&m, "%s-More: %d\n", key, len(names)-i)
				break
			}
			fmt.Fprintf(&m, "%s: %s\n", key, line(n))
		}
	}
	// All of them: each is a branch that comes back.
	for _, n := range slices.Sorted(maps.Keys(b.Others)) {
		fmt.Fprintf(&m, "Gitbox-Other: %s %s\n", b.Others[n], n)
	}
	named("Gitbox-Unsaved", append([]string(nil), b.Unsaved...), strconv.Quote)
	named("Gitbox-Left-Out", slices.Collect(maps.Keys(b.Left)), func(n string) string { return strconv.Quote(n) + " " + strconv.Quote(b.Left[n]) })
	return m.String()
}

// ParseBackup reads such a message. ok is false when it is none, or
// damaged.
func ParseBackup(msg string) (b *Backup, ok bool) {
	b = &Backup{Others: map[string]string{}, Left: map[string]string{}}
	marked := false
	for _, l := range strings.Split(msg, "\n") {
		if l == backupMark+"1" {
			marked = true
			continue
		}
		key, v, found := strings.Cut(l, ": ")
		if !marked || !found {
			continue
		}
		switch key {
		case "Gitbox-Account":
			n, login, _ := strings.Cut(v, " ")
			id, err := strconv.ParseInt(n, 10, 64)
			if err != nil || id <= 0 {
				return nil, false
			}
			b.Account, b.Login = id, login
		case "Gitbox-Branch":
			if b.Branch = v; !ValidRefName(v) {
				return nil, false
			}
		case "Gitbox-Head":
			if b.Head = v; !ValidID(v) {
				return nil, false
			}
		case "Gitbox-Other":
			id, name, _ := strings.Cut(v, " ")
			if !ValidID(id) || !ValidRefName(name) {
				return nil, false
			}
			b.Others[name] = id
		case "Gitbox-Unsaved":
			n, err := strconv.Unquote(v)
			if err != nil {
				return nil, false
			}
			b.Unsaved = append(b.Unsaved, n)
		case "Gitbox-Left-Out":
			q, err := strconv.QuotedPrefix(v)
			if err != nil {
				return nil, false
			}
			n, _ := strconv.Unquote(q)
			why, err := strconv.Unquote(strings.TrimPrefix(v[len(q):], " "))
			if err != nil {
				return nil, false
			}
			b.Left[n] = why
		}
	}
	return b, marked && b.Account > 0
}

// emptyTree is the id of a folder with nothing in it, which every
// repository knows.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// bringBack puts the project in the state that the backup rev was made
// from: its branches with their checkpoints, and the files with what was
// in no checkpoint, which they are again. The project must have no such
// changes of its own. A branch of the same name with other work on it
// stays as it is, and the one from the backup gets another name.
func (g *gitRunner) bringBack(rev string) (*Moved, *Error) {
	if !g.clean {
		return nil, &Error{Kind: ErrBadRequest, Detail: "only in Managed Mode"}
	}
	if err := g.idle(); err != nil {
		return nil, err
	}
	id, err := g.revID(rev)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, &Error{Kind: ErrBadRevision}
	}
	msg, err := g.run(MaxResultBytes, "show", "--no-patch", "--format=%B", id)
	if err != nil {
		return nil, err
	}
	b, ok := ParseBackup(string(msg))
	if !ok {
		return nil, &Error{Kind: ErrBadRevision, Detail: "it is not a backup"}
	}
	st, err := g.status()
	if err != nil {
		return nil, err
	}
	for _, f := range st.Files {
		if f.Kind != KindUntracked {
			return nil, &Error{Kind: ErrLocalChanges, Detail: f.Path}
		}
	}
	if b.Head == "" && st.Head != "" {
		return nil, &Error{Kind: ErrDiverged, Detail: "the backup is from before the first checkpoint"}
	}
	if b.Branch == "" {
		b.Branch = "from-backup"
	}
	name := b.Branch
	if b.Head != "" {
		if name, err = g.placeFor(b.Branch, b.Head); err != nil {
			return nil, err
		}
	}

	from := st.Head
	if from == "" {
		from = emptyTree
	}
	changes, err := g.writes(from, id)
	if err != nil {
		return nil, err
	}
	args := append([]string{"checkout", "--quiet", "--detach", "--no-recurse-submodules"}, g.keepIgnored()...)
	if _, err := g.run(MaxDetailBytes, append(args, id, "--")...); err != nil {
		return nil, g.stopped(changes, err)
	}
	late := g.settled(changes)

	// The files are there. Now the branches, and nothing in the index but
	// the checkpoint: the rest is again in no checkpoint.
	for other, tip := range b.Others {
		at, err := g.placeFor(other, tip)
		if err == nil {
			_, err = g.run(MaxDetailBytes, "update-ref", "-m", "gitbox: from a backup", "refs/heads/"+at, tip)
		}
		if err != nil {
			return nil, err
		}
	}
	if b.Head != "" {
		if _, err := g.run(MaxDetailBytes, "update-ref", "-m", "gitbox: from a backup", "refs/heads/"+name, b.Head); err != nil {
			return nil, err
		}
	}
	if _, err := g.run(MaxDetailBytes, "symbolic-ref", "-m", "gitbox: from a backup", "HEAD", "refs/heads/"+name); err != nil {
		return nil, err
	}
	if b.Head != "" {
		_, err = g.run(MaxDetailBytes, "reset", "--quiet", "--mixed")
	} else {
		_, err = g.run(MaxDetailBytes, "read-tree", "--empty")
	}
	if err != nil {
		return nil, err
	}
	if up, err := g.revID("refs/remotes/origin/" + name); err == nil && up != "" {
		if err := g.track(name); err != nil {
			return nil, err
		}
	}
	// From now on it is a backup of what is here.
	out, err := g.run(MaxResultBytes, "for-each-ref", "--format=%(refname)", "--points-at="+id, BackupsFound, BackupsMade)
	if err != nil {
		return nil, err
	}
	for _, ref := range strings.Fields(string(out)) {
		name := strings.TrimPrefix(strings.TrimPrefix(ref, BackupsFound), BackupsMade)
		for _, under := range []string{BackupsMade, BackupsBrought} {
			if _, err := g.run(MaxDetailBytes, "update-ref", under+name, id); err != nil {
				return nil, err
			}
		}
		if _, err := g.run(MaxDetailBytes, "update-ref", "-d", BackupsFound+name); err != nil {
			return nil, err
		}
	}
	if late != nil {
		return nil, late
	}
	return &Moved{Branch: name, Old: st.Head, New: b.Head}, nil
}

// placeFor is the name under which the branch can be at tip and no
// checkpoint is lost: its own, unless the one here has work that neither
// tip nor GitHub has.
func (g *gitRunner) placeFor(branch, tip string) (string, *Error) {
	for n := 1; n < 100; n++ {
		name := branch
		if n > 1 {
			name = fmt.Sprintf("%s-%d", branch, n)
		}
		have, err := g.revID("refs/heads/" + name)
		if err != nil {
			return "", err
		}
		if have == "" || have == tip {
			return name, nil
		}
		only, err := g.run(4096, "rev-list", "--count", have, "--not", tip, "--remotes=origin")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(string(only)) == "0" {
			return name, nil
		}
	}
	return "", &Error{Kind: ErrExists}
}

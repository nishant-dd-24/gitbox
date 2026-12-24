package gitop

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Before Git changes files in Managed Mode, Gitbox looks at each of them
// itself (WINDOWS.md §10, S10). Git by default writes over a file that it
// ignores, such as the user's own database, and when another program
// keeps a file open it stops half way: some files are new, the commit is
// not. Other modes leave this to Git, as before.

// change is a file that differs between two commits: the ids of its
// contents before and after, "" for none.
type change struct{ path, old, new string }

// between lists what differs from commit a to commit b.
func (g *gitRunner) between(a, b string) ([]change, *Error) {
	out, err := g.run(MaxResultBytes, "diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", a, b, "--")
	if err != nil {
		return nil, err
	}
	f := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	var all []change
	for i := 0; i+1 < len(f); i += 2 {
		// :100644 100644 OLD NEW M
		m := strings.Fields(f[i])
		if len(m) != 5 || !ValidPath(f[i+1]) {
			return nil, &Error{Kind: ErrGitFailed, Detail: "git diff-tree gave an unexpected line"}
		}
		c := change{path: f[i+1], old: m[2], new: m[3]}
		if strings.Trim(c.old, "0") == "" {
			c.old = ""
		}
		if strings.Trim(c.new, "0") == "" {
			c.new = ""
		}
		all = append(all, c)
	}
	return all, nil
}

// writes lists what going from commit a to commit b writes, once Git can
// do all of it. a may be "", before the first commit.
func (g *gitRunner) writes(a, b string) ([]change, *Error) {
	if !g.clean || a == "" || a == b {
		return nil, nil
	}
	all, err := g.between(a, b)
	if err == nil {
		err = g.ready(all)
	}
	if err != nil {
		return nil, err
	}
	if afterReady != nil {
		afterReady()
	}
	return all, nil
}

// afterReady, in tests, runs between the look at the files and Git.
var afterReady func()

// brings is writes for combining the commit theirs into ours: what theirs
// changed since the two parted.
func (g *gitRunner) brings(ours, theirs string) ([]change, *Error) {
	if !g.clean {
		return nil, nil
	}
	base, err := g.run(4096, "merge-base", ours, theirs)
	if err != nil {
		return nil, nil // no common history, which Git refuses itself
	}
	return g.writes(strings.TrimSpace(string(base)), theirs)
}

// changed is ready for the files that differ from the last commit.
func (g *gitRunner) changed() *Error {
	if !g.clean {
		return nil
	}
	out, err := g.run(maxNames, "diff", "--name-only", "-z", "--no-renames", "HEAD", "--")
	if err != nil {
		return err
	}
	return g.free(strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"))
}

// free refuses with ErrInUse when another program holds one of the files.
func (g *gitRunner) free(paths []string) *Error {
	if !g.clean {
		return nil
	}
	var inUse []string
	for _, p := range paths {
		if p != "" && fsafe.Free(filepath.Join(g.dir, filepath.FromSlash(p))) != nil {
			inUse = append(inUse, p)
		}
	}
	if len(inUse) > 0 {
		return &Error{Kind: ErrInUse, Detail: names(inUse)}
	}
	return nil
}

// keepIgnored are the arguments by which checkout and merge themselves
// refuse to write over an ignored file, should one appear just now.
func (g *gitRunner) keepIgnored() []string {
	if !g.clean {
		return nil
	}
	return []string{"--no-overwrite-ignore"}
}

// stopped is what a pull or a switch that Git gave up reports, once what
// it had done is undone.
func (g *gitRunner) stopped(changes []change, err *Error) *Error {
	if !g.clean {
		return err
	}
	var paths []string
	for _, c := range changes {
		paths = append(paths, c.path)
	}
	busy := g.free(paths) // before a program that was in the way lets go
	g.putBack(changes)
	if busy != nil {
		return busy
	}
	return err
}

// ready is whether Git can write all of these files and lose nothing: it
// refuses with ErrInTheWay when one that Git does not keep is in the way,
// and with ErrInUse when another program holds one open. Nothing has been
// changed then.
func (g *gitRunner) ready(changes []change) *Error {
	if !g.clean || len(changes) == 0 {
		return nil
	}
	out, err := g.run(maxNames, "ls-files", "-z")
	if err != nil {
		return err
	}
	kept := map[string]bool{} // files and the folders they are in
	for _, p := range strings.Split(string(out), "\x00") {
		for p = foldName(p); p != "" && p != "." && !kept[p]; p = path.Dir(p) {
			kept[p] = true
		}
	}
	var inTheWay, paths []string
	for _, c := range changes {
		if c.new != "" {
			if p := g.other(c.path, kept); p != "" {
				inTheWay = append(inTheWay, p)
				continue
			}
		}
		paths = append(paths, c.path)
	}
	if len(inTheWay) > 0 {
		return &Error{Kind: ErrInTheWay, Detail: names(inTheWay)}
	}
	return g.free(paths)
}

// other is the file or folder that Git does not keep and that stands
// where p is to be written, or "".
func (g *gitRunner) other(p string, kept map[string]bool) string {
	// A file where a folder on the way would be.
	for i, r := range p {
		if r != '/' {
			continue
		}
		dir := p[:i]
		fi, err := os.Lstat(filepath.Join(g.dir, filepath.FromSlash(dir)))
		if err != nil {
			return "" // not there, so p is not either
		}
		if !fi.IsDir() {
			if kept[foldName(dir)] {
				return "" // Git takes its own file away first
			}
			return dir
		}
	}
	full := filepath.Join(g.dir, filepath.FromSlash(p))
	fi, err := os.Lstat(full)
	if err != nil {
		return ""
	}
	if !fi.IsDir() {
		if kept[foldName(p)] {
			return ""
		}
		return p
	}
	// A folder where the file goes: everything in it must be Git's.
	found := ""
	filepath.WalkDir(full, func(at string, d fs.DirEntry, err error) error {
		rel, e := filepath.Rel(g.dir, at)
		if err != nil || e != nil {
			found = p
			return fs.SkipAll
		}
		if rel = filepath.ToSlash(rel); !d.IsDir() && !kept[foldName(rel)] {
			found = rel
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// maxNames bounds the list of a repository's file names.
const maxNames = 64 << 20

// names is a list for Error.Detail, which cut shortens.
func names(paths []string) string {
	const most = 5
	s := strings.Join(paths[:min(len(paths), most)], ", ")
	if n := len(paths) - most; n > 0 {
		s += " and " + strconv.Itoa(n) + " more"
	}
	return cut(s)
}

// putBack undoes what a pull or a switch did before it stopped half way,
// as when a program opened a file in just that moment. Git had checked
// that none of these files had changes of the user's. So a file that is
// gone, or is as the other commit has it, was Git's doing, and only such
// a file is put back; anything else is left alone.
func (g *gitRunner) putBack(changes []change) {
	if !g.clean {
		return
	}
	var restore []string
	for _, c := range changes {
		full := filepath.Join(g.dir, filepath.FromSlash(c.path))
		fi, err := os.Lstat(full)
		there := err == nil && fi.Mode().IsRegular()
		theirs := there && c.new != "" && g.isBlob(c.path, c.new)
		switch {
		case c.old != "" && (os.IsNotExist(err) || theirs):
			restore = append(restore, c.path)
		case c.old == "" && theirs:
			os.Remove(full)
		}
	}
	const each = 100 // a command line has a limit
	for len(restore) > 0 {
		n := min(len(restore), each)
		_, _ = g.run(MaxDetailBytes, append([]string{"checkout", "--quiet", "--no-recurse-submodules", "HEAD", "--"}, restore[:n]...)...)
		restore = restore[n:]
	}
}

// settled looks after a pull or a switch that Git says it finished. For a
// file that a program had opened in just that moment Git only warns and
// goes on: an old file stays, and the next checkpoint would bring it back
// and undo the other version. So Gitbox tries those again for a moment,
// and names with ErrLeftOver what is still as before.
func (g *gitRunner) settled(changes []change) *Error {
	if !g.clean || len(changes) == 0 {
		return nil
	}
	out, err := g.run(maxNames, "diff", "--name-only", "-z", "--no-renames", "HEAD", "--")
	if err != nil {
		return err
	}
	differs := map[string]bool{}
	for _, p := range strings.Split(string(out), "\x00") {
		differs[p] = true
	}
	var left []string
	for _, c := range changes {
		full := filepath.Join(g.dir, filepath.FromSlash(c.path))
		fi, err := os.Lstat(full)
		there := err == nil && fi.Mode().IsRegular()
		old := there && c.old != "" && (c.new == "" || differs[c.path]) && g.isBlob(c.path, c.old)
		if !old && (there || c.new == "" || !os.IsNotExist(err)) {
			continue // done, or the user's own
		}
		done := false
		for try := 0; try < 15 && !done; try++ {
			if try > 0 {
				time.Sleep(200 * time.Millisecond)
			}
			if c.new == "" {
				done = os.Remove(full) == nil
			} else {
				_, err := g.run(MaxDetailBytes, "checkout", "--quiet", "--no-recurse-submodules", "HEAD", "--", c.path)
				done = err == nil && (c.old == "" || !g.isBlob(c.path, c.old))
			}
		}
		if !done {
			left = append(left, c.path)
		}
	}
	if len(left) > 0 {
		return &Error{Kind: ErrLeftOver, Detail: names(left)}
	}
	return nil
}

// isBlob is whether the file at p has the contents id, as Git keeps them.
func (g *gitRunner) isBlob(p, id string) bool {
	out, err := g.run(4096, "hash-object", "--", p)
	return err == nil && strings.TrimSpace(string(out)) == id
}

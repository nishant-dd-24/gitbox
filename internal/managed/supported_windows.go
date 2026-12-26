package managed

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// maxList is the most that a listing of a commit's files may take.
const maxList = 64 << 20

// Unsupported is what a commit needs that Managed Mode does not have.
type Unsupported struct {
	Needs []string
	// Whole: it is the project itself, not one of its versions.
	Whole bool
}

func (u *Unsupported) Error() string {
	return "Managed Mode cannot open this project: " + strings.Join(u.Needs, "; ")
}

// Supported says whether the project's folder can hold the commit rev as
// it was meant, and returns an *Unsupported if not. It reads only the
// metadata, so it comes before anything is written: after a clone, and
// before a pull or a switch.
//
// Git itself would go on in each of these cases: a submodule stays an
// empty folder, a file in Git LFS is a few lines of text that name it,
// and of two names that Windows takes for one only one file is written.
func (p *Project) Supported(ctx context.Context, rev string) error {
	list, err := p.query(ctx, "ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return err
	}
	var subs, bad, same []string
	seen := map[string]string{}
	for _, e := range strings.Split(strings.TrimSuffix(list, "\x00"), "\x00") {
		if e == "" {
			continue
		}
		meta, name, ok := strings.Cut(e, "\t")
		if !ok {
			return fmt.Errorf("git ls-tree gave an unexpected line")
		}
		if strings.HasPrefix(meta, "160000 ") {
			subs = append(subs, name)
		}
		if !holds(name) {
			bad = append(bad, name)
		}
		// A folder may stand in two spellings as well: both files are
		// kept then, but in one folder, which is no loss. A file and a
		// folder of one name are, so every folder on the way counts.
		key := winsys.UpperName(name)
		if other, ok := seen[key]; ok {
			same = append(same, other+" and "+name)
		}
		seen[key] = name
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			k := winsys.UpperName(d) + "/"
			if _, ok := seen[k]; ok {
				break
			}
			seen[k] = d
		}
	}
	for k, name := range seen {
		if file, ok := seen[strings.TrimSuffix(k, "/")]; ok && strings.HasSuffix(k, "/") {
			same = append(same, file+" and the folder "+name)
		}
	}
	slices.Sort(same)
	filters, err := p.filters(ctx, rev)
	if err != nil {
		return err
	}
	u := &Unsupported{}
	add := func(what string, names []string) {
		if len(names) > 0 {
			u.Needs = append(u.Needs, what+" ("+some(names)+")")
		}
	}
	add("it uses submodules", subs)
	if slices.Contains(filters, "lfs") {
		u.Needs = append(u.Needs, "it keeps files in Git LFS")
		filters = slices.DeleteFunc(filters, func(f string) bool { return f == "lfs" })
	}
	add("it needs Git filter programs", filters)
	add("it has names that Windows does not allow", bad)
	add("it has names that Windows takes for the same one", same)
	if len(u.Needs) == 0 {
		return nil
	}
	return u
}

// Plain is the error in words for the user (app.Explained).
func (u *Unsupported) Plain() (what, safe, next string) {
	if u.Whole {
		return "This project needs something that Gitbox for Windows does not have: " + strings.Join(u.Needs, "; ") + ".",
			"Nothing was downloaded.",
			"Ask your team whether the project can do without it, or work on it on another computer."
	}
	return "The other version needs something that Gitbox for Windows does not have: " + strings.Join(u.Needs, "; ") + ".",
		"Nothing was changed, and your files are as they were.",
		"Ask your team whether the project can do without it, or work on that version on another computer."
}

// target is the commit whose files req brings into the project's folder,
// or "" when it brings none that were not there before.
func (p *Project) target(ctx context.Context, req *gitop.Request) string {
	var try []string
	switch req.Op {
	case gitop.OpPull:
		try = []string{"refs/remotes/origin/" + req.Branch}
	case gitop.OpMerge, gitop.OpReset, gitop.OpBringBack:
		try = []string{req.Rev}
	case gitop.OpSwitch:
		if req.Create {
			try = []string{req.Rev}
		} else {
			try = []string{"refs/heads/" + req.Branch, "refs/remotes/origin/" + req.Branch}
		}
	}
	for _, rev := range try {
		if rev == "" {
			continue
		}
		if id, err := p.query(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}"); err == nil {
			return strings.TrimSpace(id)
		}
	}
	return "" // the operation itself says that there is no such version
}

// some is the first three names, and how many more there are.
func some(names []string) string {
	var out []string
	for _, n := range names[:min(3, len(names))] {
		out = append(out, fmt.Sprintf("%q", n))
	}
	s := strings.Join(out, ", ")
	if n := len(names) - 3; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}

// holds reports whether Windows can have a file of that path, given with
// forward slashes. Git's own folder is no place for a file either.
func holds(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if winsys.NameTrouble(part) != "" || strings.EqualFold(part, ".git") || strings.EqualFold(part, "git~1") {
			return false
		}
	}
	return true
}

// filters names the filter programs that the commit's .gitattributes ask
// for. Gitbox configures none, so Git would leave the files as they are
// in the repository.
func (p *Project) filters(ctx context.Context, rev string) ([]string, error) {
	out, err := p.query(ctx, "grep", "-h", "-a", "--no-color", "--no-line-number", "--no-column", "-E", "-e", `[[:space:]]filter=`,
		rev, "--", ":(glob,icase,top)**/.gitattributes")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 { // none
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return filterNames(out), nil
}

// filterNames are the filter programs that lines of a .gitattributes name.
func filterNames(lines string) []string {
	var names []string
	for _, line := range strings.Split(lines, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		for _, f := range fields[1:] {
			if n, ok := strings.CutPrefix(f, "filter="); ok && n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	return names
}

// query runs a git command that only reads the project's metadata.
func (p *Project) query(ctx context.Context, args ...string) (string, error) {
	return p.feed(ctx, "", time.Minute, args...)
}

// feed runs a git command on the project's metadata, with in as its input.
func (p *Project) feed(ctx context.Context, in string, limit time.Duration, args ...string) (string, error) {
	return p.feedIn(ctx, nil, in, limit, args...)
}

// feedIn is feed with more in the command's environment.
func (p *Project) feedIn(ctx context.Context, env []string, in string, limit time.Duration, args ...string) (string, error) {
	c := exec.Command(p.git, append(gitop.ManagedArgs(), args...)...)
	c.Dir = p.dir
	if in != "" {
		c.Stdin = strings.NewReader(in)
	}
	c.Env = winproc.Env(baseEnv(p.git), append(gitop.ManagedEnv(p.GitDir(), p.Folder), env...)...)
	out, errb := &capped{n: maxList}, &capped{n: gitop.MaxDetailBytes}
	c.Stdout, c.Stderr = out, errb
	err := winproc.Run(ctx, c, limit)
	if err == nil && out.over {
		err = fmt.Errorf("its answer is larger than %d bytes", maxList)
	}
	if err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

//go:build !windows

package trusted

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/fdguard"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/gitstate"
)

// The local steps run as the user's own git, in the native repository,
// with the user's configuration and hooks, as `git push` and `git fetch`
// would run if they typed them (D-072). No credential exists while they
// run: they happen before the network step's sign-in and after its
// token is wiped, and they never reach the network.

// native runs the user's git in the native repository at dir.
func native(ctx context.Context, dir string, args ...string) (string, error) {
	// Nothing Gitbox inherited reaches the user's hooks, and Git's
	// location overrides cannot point it at another repository.
	if err := fdguard.CloseOnExecAbove(2); err != nil {
		return "", err
	}
	c, sctx, cancel := stepCommand(ctx, localStepLimit, "git", append([]string{"-C", dir}, args...)...)
	defer cancel()
	c.Dir = dir
	c.Env = NativeEnv(os.Environ())
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		if sctx.Err() != nil {
			return "", fmt.Errorf("git %s did not finish in %s; it was stopped", args[0], localStepLimit)
		}
		d := strings.TrimSpace(errb.String())
		if d == "" {
			d = err.Error()
		}
		if len(d) > gitop.MaxDetailBytes {
			d = d[:gitop.MaxDetailBytes]
		}
		return "", fmt.Errorf("git %s: %s", args[0], d)
	}
	return strings.TrimSpace(out.String()), nil
}

// ObjectsOf returns the objects directory and object format of the
// native repository at dir, as its git reports them. The network sandbox
// is given that directory, so it must be the repository's own
// .git/objects: a link there, or a .git/commondir that names another
// repository, would show the sandbox a folder the user never opened.
func ObjectsOf(ctx context.Context, dir string) (objects, format string, err error) {
	out, err := native(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "objects", "--show-object-format")
	if err != nil {
		return "", "", err
	}
	f := strings.Split(out, "\n")
	if len(f) != 2 || !filepath.IsAbs(f[0]) {
		return "", "", fmt.Errorf("unexpected git rev-parse output")
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", err
	}
	own := filepath.Join(root, ".git", "objects")
	if got, err := filepath.EvalSymlinks(f[0]); err != nil {
		return "", "", err
	} else if got != own {
		return "", "", refuse("the objects of %s are kept in %s, outside its own .git directory; Gitbox does not show another folder to the sandbox that reaches GitHub", root, got)
	}
	return own, f[1], nil
}

// SeedRemotes copies the native repository's remote-tracking branches
// (refs/remotes/origin/*) into t. They are read with the user's git and
// written by Gitbox, so no hook runs.
func SeedRemotes(ctx context.Context, dir string, t *Transfer) error {
	out, err := native(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/remotes/origin/")
	if err != nil {
		return err
	}
	refs := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		id, name, ok := strings.Cut(l, " ")
		if !ok || name == "refs/remotes/origin/HEAD" {
			continue
		}
		refs[name] = id
	}
	return t.Seed(refs)
}

// Stage prepares t for uploading branch: the remote-tracking branches,
// then the branch itself by the user's own `git push` to a path, so their
// pre-push hook runs here, with no credential anywhere.
func Stage(ctx context.Context, dir string, t *Transfer, branch string) error {
	if !gitstate.ValidRef("refs/heads/" + branch) {
		return fmt.Errorf("unusable branch name %q", branch)
	}
	if err := SeedRemotes(ctx, dir, t); err != nil {
		return err
	}
	_, err := native(ctx, dir, "push", "--quiet", "--no-tags", "--recurse-submodules=no", "--",
		t.Dir, "refs/heads/"+branch+":refs/heads/"+branch)
	return err
}

// Collect brings what the network step learnt about GitHub back into
// the native repository by the user's own `git fetch` from a path: the
// remote-tracking branches, pruned when all of them were fetched, and
// the replaced-branch records a lease upload keeps (gitop.ReplacedRef).
func Collect(ctx context.Context, dir string, t *Transfer, prune bool) error {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, "--", t.Dir, "+refs/remotes/origin/*:refs/remotes/origin/*")
	if _, err := native(ctx, dir, args...); err != nil {
		return err
	}
	if out, err := native(ctx, dir, "ls-remote", "--", t.Dir, gitop.ReplacedPrefix+"*"); err == nil && out != "" {
		_, err = native(ctx, dir, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head",
			"--", t.Dir, gitop.ReplacedPrefix+"*:"+gitop.ReplacedPrefix+"*")
		return err
	}
	return nil
}

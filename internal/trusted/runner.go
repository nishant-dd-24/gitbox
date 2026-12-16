package trusted

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Native runs the local steps of Git operations against a native
// repository (D-072, PLAN 18.6): `gitbox __gitop --native PATH`, as the
// user, with the user's Git configuration and hooks, the request on
// standard input and the result on standard output. Nothing else is
// passed: no descriptor beyond the three, and an environment without
// Git's location overrides.
type Native struct {
	Repo *Repo
	Self string // the gitbox binary
	// BeforeWrite runs before every operation that may change the
	// repository, to take a recovery snapshot (D-075). Without it, such
	// operations are refused.
	BeforeWrite func(ctx context.Context, name string) error
	// Net reaches GitHub for fetches and uploads. Without it they are
	// refused.
	Net *Network
	// Timeout bounds one local step; 0 is 10 minutes.
	Timeout time.Duration
}

// ErrNetworkStep: uploads and fetches reach GitHub only through the
// transfer repository and the sandboxed network step (D-073), never from
// the native repository; without a Network they are refused.
var ErrNetworkStep = errors.New("this repository has no GitHub repository for Gitbox's network step, so nothing was uploaded or fetched")

// ErrNoSnapshot: an operation that may write was refused because no
// recovery snapshot could be taken first.
var ErrNoSnapshot = errors.New("no recovery copy could be taken first, so nothing was changed")

// Run carries out one request. name is the operation, for messages.
func (n *Native) Run(ctx context.Context, name string, request []byte, write, network bool) ([]byte, error) {
	if network && (n.Net == nil || n.Net.Open == nil) {
		return nil, ErrNetworkStep
	}
	if n.Repo == nil || n.Repo.dir == nil {
		return nil, errors.New("the repository is not open")
	}
	if n.Repo.Moved() {
		return nil, fmt.Errorf("%s is no longer the folder Gitbox opened (it was moved or replaced); nothing was changed. Open it again", n.Repo.Path)
	}
	if err := CheckGitLocks(n.Repo.GitDir); err != nil {
		return nil, err
	}
	if write {
		if n.BeforeWrite == nil {
			return nil, fmt.Errorf("%s: %w", name, ErrNoSnapshot)
		}
		if err := n.BeforeWrite(ctx, name); err != nil {
			return nil, fmt.Errorf("%s: %w: %v", name, ErrNoSnapshot, err)
		}
	}
	if network {
		return n.network(ctx, name, request)
	}
	return n.local(ctx, name, request)
}

// local runs one request as the user's git in the native repository.
func (n *Native) local(ctx context.Context, name string, request []byte) ([]byte, error) {
	t := n.Timeout
	if t == 0 {
		t = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	c := exec.CommandContext(ctx, n.Self, "__gitop", "--native", n.Repo.Path)
	c.Dir = n.Repo.Path
	c.Env = NativeEnv(os.Environ())
	c.Stdin = bytes.NewReader(request)
	var out bytes.Buffer
	var errb strings.Builder
	lim := &capped{w: &out, n: gitop.MaxResultBytes}
	c.Stdout, c.Stderr = lim, &capped{w: &errb, n: gitop.MaxDetailBytes}
	err := c.Run()
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s did not finish in %s; it was stopped", name, t)
	case err != nil:
		d := strings.TrimSpace(errb.String())
		if d == "" {
			d = err.Error()
		}
		return nil, fmt.Errorf("the Git helper failed: %s", d)
	case lim.over:
		return nil, fmt.Errorf("the Git helper's answer is larger than %d bytes", gitop.MaxResultBytes)
	}
	return out.Bytes(), nil
}

// gitLocationVars point Git at another repository, index or work tree,
// or add configuration; they are removed so that a local step works on
// the repository Gitbox opened and nothing else.
var gitLocationVars = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE",
	"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM",
	"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	"GIT_REPLACE_REF_BASE", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE",
	"GIT_QUARANTINE_PATH", "GIT_PREFIX", "GIT_INTERNAL_SUPER_PREFIX",
}

// NativeEnv is env without Git's location and configuration overrides
// (GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n included). The user's own
// configuration files, GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM stay:
// local steps run as the user's Git would.
func NativeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop := strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_")
		for _, v := range gitLocationVars {
			if k == v {
				drop = true
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

// capped keeps the first n bytes written and notes whether there were more.
type capped struct {
	w    interface{ Write([]byte) (int, error) }
	n    int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.n {
		c.over = true
		c.w.Write(p[:c.n])
		c.n = 0
		return len(p), nil
	}
	c.n -= len(p)
	return c.w.Write(p)
}

//go:build !windows

package trusted

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Courier carries one fetch or upload request to the sandboxed network
// step, for the transfer repository named dir under the courier's area
// (session.Courier, D-078).
type Courier interface {
	Do(dir string, request []byte) ([]byte, error)
}

// Network is how a Trusted session reaches GitHub (D-073): every fetch
// and upload happens in a transfer repository made for it in Area, which
// the network step sees as /workspace, beside the native objects it sees
// read-only. The native repository itself is only ever touched by the
// user's own git, before and after, with no credential anywhere.
type Network struct {
	Area    string // where transfer repositories are made
	Objects string // the native repository's objects directory
	Format  string // its object format
	// Open gives the courier for one operation and a function to call
	// when the operation is over. With the session-long sign-in (D-078)
	// that is the session's one courier and release does nothing; with
	// sign-in for every operation (D-079) it is a new one, and release
	// ends it.
	Open func(ctx context.Context) (c Courier, release func(), err error)

	seq atomic.Int64
}

// network carries out a fetch, upload or get latest (D-073). The caller
// has already made its checks and taken the snapshot.
func (n *Native) network(ctx context.Context, name string, request []byte) ([]byte, error) {
	if n.Net == nil || n.Net.Open == nil {
		return nil, ErrNetworkStep
	}
	req, err := gitop.ParseRequest(bytes.NewReader(request))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	k := n.Net.seq.Add(1)
	if k > 999999999 {
		return nil, errors.New("too many network steps in one session")
	}
	dir := fmt.Sprintf("t%d", k)
	t, err := NewTransfer(filepath.Join(n.Net.Area, dir), n.Net.Objects, n.Net.Format)
	if err != nil {
		return nil, err
	}
	defer t.Remove()

	// The local half before: the remote-tracking branches, and for an
	// upload the branch itself, by the user's own git push to a path, so
	// their pre-push hook runs here and not in the sandbox.
	switch req.Op {
	case gitop.OpPush:
		err = Stage(ctx, n.Repo.Path, t, req.Branch)
	case gitop.OpFetch, gitop.OpPull:
		err = SeedRemotes(ctx, n.Repo.Path, t)
	default:
		return nil, fmt.Errorf("%s does not reach GitHub", req.Op)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: preparing the upload on this computer: %w", name, err)
	}

	// The network step: fetch for get latest, the request itself
	// otherwise.
	sent := request
	if req.Op == gitop.OpPull {
		if sent, err = json.Marshal(gitop.Request{Version: gitop.Version, Op: gitop.OpFetch}); err != nil {
			return nil, err
		}
	}
	c, release, err := n.Net.Open(ctx)
	if err != nil {
		return nil, err
	}
	out, err := c.Do(dir, sent)
	release()
	if err != nil {
		return nil, err
	}
	var head struct {
		Error *gitop.Error `json:"error"`
	}
	if json.Unmarshal(out, &head) != nil {
		return nil, errors.New("the network step's answer cannot be read")
	}
	if head.Error != nil {
		return out, nil // GitHub refused, or nothing could be fetched
	}

	// The local half after: what GitHub has, back into the native
	// repository by the user's own git fetch from a path.
	if err := Collect(ctx, n.Repo.Path, t, req.Op != gitop.OpPush); err != nil {
		return nil, fmt.Errorf("%s: GitHub answered, but bringing its branches into %s failed: %w", name, n.Repo.Path, err)
	}
	switch req.Op {
	case gitop.OpPush:
		return out, nil
	case gitop.OpFetch:
		// The transfer repository has no branches of the user's; the
		// answer is the native repository's branches as they are now.
		b, err := json.Marshal(gitop.Request{Version: gitop.Version, Op: gitop.OpBranches})
		if err != nil {
			return nil, err
		}
		return n.local(ctx, name, b)
	default: // get latest: the fast-forward, as the user's git
		return n.local(ctx, name, request)
	}
}

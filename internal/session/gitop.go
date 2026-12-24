//go:build !windows

package session

import (
	"fmt"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// gitOpIO carries a Git operation's request into the sandbox and its
// result out (PLAN 13.1).
type gitOpIO struct {
	op       *GitOp
	inR, inW *os.File
	outR     *os.File
	outW     *os.File
	read     chan capped
}

func newGitOpIO(op *GitOp) (*gitOpIO, error) {
	if op.Result == nil || len(op.Request) > gitop.MaxRequestBytes {
		return nil, fmt.Errorf("git %s: bad operation", op.Name)
	}
	g := &gitOpIO{op: op, read: make(chan capped, 1)}
	var err error
	if g.inR, g.inW, err = os.Pipe(); err != nil {
		return nil, err
	}
	if g.outR, g.outW, err = os.Pipe(); err != nil {
		g.inR.Close()
		g.inW.Close()
		return nil, err
	}
	go func() {
		// A helper that exits without reading ends this with EPIPE.
		_, _ = g.inW.Write(op.Request)
		g.inW.Close()
	}()
	go func() { g.read <- readCapped(g.outR, gitop.MaxResultBytes) }()
	return g, nil
}

// started releases the supervisor's copies of the sandbox's ends, so the
// reader sees the end of the output when the helper exits.
func (g *gitOpIO) started() {
	g.inR.Close()
	g.outW.Close()
}

// result waits for the helper's output and stores it.
func (g *gitOpIO) result() error {
	g.outW.Close()
	o := <-g.read
	if o.over {
		return fmt.Errorf("git %s: the answer is larger than %d bytes", g.op.Name, gitop.MaxResultBytes)
	}
	*g.op.Result = o.b
	return nil
}

// close releases every descriptor; closing the read end ends a reader
// that still waits.
func (g *gitOpIO) close() error {
	g.inR.Close()
	g.inW.Close()
	g.outW.Close()
	g.outR.Close()
	return nil
}

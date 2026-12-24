//go:build !windows

package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// NetworkSteps is how a Trusted session reaches GitHub (D-073, D-078,
// D-079): Open gives the network step for one fetch or upload, which
// runs in the transfer repository it names under Area, with the native
// objects read-only. With the session-long sign-in it is one courier,
// started at the first step and kept until Close; with sign-in for every
// operation, each request is a session of its own.
type NetworkSteps struct {
	Params         Params // the template: backend, configuration, Repo
	Area, Objects  string
	EveryOperation bool
	// Notice hears what the user should know, such as a courier that
	// ended on its own and is started again.
	Notice func(string)

	mu      sync.Mutex
	courier *Courier
	ended   chan error
}

// Step carries one request to the network step.
type Step interface {
	Do(dir string, request []byte) ([]byte, error)
}

// Open gives the network step for one operation, and a function to call
// once the operation is over.
func (n *NetworkSteps) Open(ctx context.Context) (Step, func(), error) {
	if n.EveryOperation {
		return &oneStep{n: n}, func() {}, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.courier != nil {
		select {
		case err := <-n.ended:
			// It ended on its own: sign in again rather than fail every
			// later step.
			n.courier = nil
			if n.Notice != nil {
				why := "it ended"
				if err != nil {
					why = err.Error()
				}
				n.Notice(fmt.Sprintf("the signed-in GitHub sandbox ended (%s); signing in again", why))
			}
		default:
			return n.courier, func() {}, nil
		}
	}
	c, err := NewCourier(n.Area, n.Objects)
	if err != nil {
		return nil, nil, err
	}
	p := n.Params
	p.Courier, p.GitOp, p.Transfer, p.Upload = c, nil, nil, nil
	ended := make(chan error, 1)
	go func() {
		code, err := Run(context.WithoutCancel(ctx), p)
		if err == nil && code != 0 {
			err = fmt.Errorf("it exited with status %d", code)
		}
		ended <- err
	}()
	n.courier, n.ended = c, ended
	return c, func() {}, nil
}

// Close ends the courier, if one is up, and waits up to wait for its
// session to clean up, credential wiped.
func (n *NetworkSteps) Close(wait time.Duration) error {
	n.mu.Lock()
	c, ended := n.courier, n.ended
	n.courier = nil
	n.mu.Unlock()
	if c == nil {
		return nil
	}
	c.Close()
	select {
	case err := <-ended:
		return err
	case <-time.After(wait):
		return errors.New("the signed-in GitHub sandbox did not end in time; run 'gitbox --cleanup'")
	}
}

// oneStep signs in for one request (D-079): the request is a session of
// its own, ended, its credential wiped, when it returns.
type oneStep struct{ n *NetworkSteps }

func (s *oneStep) Do(dir string, request []byte) ([]byte, error) {
	if !gitop.ValidTransferName(dir) {
		return nil, errors.New("bad transfer repository name")
	}
	var out []byte
	p := s.n.Params
	p.Courier, p.Upload = nil, nil
	p.Transfer = &Transfer{Dir: filepath.Join(s.n.Area, dir), Objects: s.n.Objects}
	p.GitOp = &GitOp{Name: "network step", Request: request, Write: true, Network: true, Result: &out}
	code, err := Run(context.Background(), p)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("the network step exited with status %d", code)
	}
	return out, nil
}

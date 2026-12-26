package courier

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
)

// ErrGone: the courier has ended, and the sign-in with it.
var ErrGone = errors.New("the part of Gitbox that holds the GitHub sign-in has stopped")

// cancelLimit is how long a withdrawn question may take to be answered.
var cancelLimit = 10 * time.Second

// Client is Gitbox's side of the pipes. Its methods may be called from
// several goroutines; the questions go one after another.
type Client struct {
	// Log hears what the courier writes into the log; may be nil.
	Log func(string)

	out  *frames
	in   io.Reader
	end  func() error // closes the pipes, which ends the courier
	mu   sync.Mutex   // one question at a time
	last uint64
	dead atomic.Bool
}

// NewClient speaks to the courier at the other end of in and out. end
// closes both.
func NewClient(in io.Reader, out io.Writer, end func() error) *Client {
	return &Client{in: in, out: &frames{w: out}, end: end}
}

// Close ends the courier, which erases the credential.
func (c *Client) Close() error {
	c.dead.Store(true)
	return c.end()
}

// Alive is false after Close, or once the courier was found gone.
func (c *Client) Alive() bool { return !c.dead.Load() }

// Open tells the courier which repository it is for; without one, Bind does.
func (c *Client) Open(ctx context.Context, set Settings) error {
	set.Version = Version
	_, err := c.ask(ctx, ask{Op: opOpen, Open: &set}, nil, nil, nil)
	return err
}

// SignIn runs the device flow. shown gets the code that the user types.
func (c *Client) SignIn(ctx context.Context, shown func(Code)) (*auth.Grant, error) {
	a, err := c.ask(ctx, ask{Op: opSignIn}, nil, nil, shown)
	if err != nil {
		return nil, err
	}
	if a.Grant == nil {
		return nil, c.gone(errFrame)
	}
	return a.Grant, nil
}

// List are the repositories to choose from while the courier has none.
func (c *Client) List(ctx context.Context) (*Listed, error) {
	a, err := c.ask(ctx, ask{Op: opList}, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if a.Listed == nil {
		return nil, c.gone(errFrame)
	}
	return a.Listed, nil
}

// Bind chooses the courier's repository, if Open named none. That works once.
func (c *Client) Bind(ctx context.Context, b Binding) (*auth.Grant, error) {
	a, err := c.ask(ctx, ask{Op: opBind, Bind: &b}, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if a.Grant == nil {
		return nil, c.gone(errFrame)
	}
	return a.Grant, nil
}

// Git sends one request of Git's to GitHub, with body if it is not for the
// list of refs, and writes what comes back to out.
func (c *Client) Git(ctx context.Context, r GitRequest, body io.Reader, out io.Writer) error {
	_, err := c.ask(ctx, ask{Op: opGit, Git: &r}, body, out, nil)
	return err
}

// Revoke has GitHub revoke the credential. The courier erases its own in
// every case.
func (c *Client) Revoke(ctx context.Context) (*Revoked, error) {
	a, err := c.ask(ctx, ask{Op: opRevoke}, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if a.Revoked == nil {
		return nil, c.gone(errFrame)
	}
	return a.Revoked, nil
}

// gone ends a courier that does not answer as it should.
func (c *Client) gone(err error) error {
	c.Close()
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, os.ErrClosed) {
		return ErrGone
	}
	return fmt.Errorf("%w (%v)", ErrGone, err)
}

func (c *Client) ask(ctx context.Context, q ask, body io.Reader, out io.Writer, shown func(Code)) (*answer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.dead.Load() {
		return nil, ErrGone
	}
	c.last++
	q.ID = c.last
	if err := c.out.json(frameAsk, &q); err != nil {
		return nil, c.gone(err)
	}

	// The question's body goes out piece by piece, as it is wanted. Its
	// source may take long, and must not stop the answer from being read.
	over := make(chan struct{})
	defer close(over)
	want := make(chan struct{}, 1)
	var sending sync.Mutex // held while a piece goes out; the answer ends that
	answered := false
	var broke error // of the source
	send := func(kind byte, b []byte) {
		sending.Lock()
		defer sending.Unlock()
		if !answered {
			_ = c.out.send(kind, b)
		}
	}
	go func() {
		buf := make([]byte, pieceSize)
		for {
			select {
			case <-over:
				return
			case <-want:
			}
			n, err := 0, error(io.EOF)
			if body != nil {
				for n, err = 0, nil; n == 0 && err == nil; {
					n, err = body.Read(buf)
				}
			}
			switch {
			case n > 0:
				send(frameData, buf[:n])
			case errors.Is(err, io.EOF):
				send(frameEnd, nil)
				return
			default:
				sending.Lock()
				broke = err
				sending.Unlock()
				send(frameCancel, nil)
				return
			}
		}
	}()

	// Withdrawn, the question still gets its answer. One that does not
	// come means that the courier hangs.
	stop := context.AfterFunc(ctx, func() {
		t := time.AfterFunc(cancelLimit, func() { c.Close() })
		defer t.Stop()
		send(frameCancel, nil)
		<-over
	})
	defer stop()

	var full error // of out
	for {
		kind, b, err := readFrame(c.in)
		if err != nil {
			err = c.gone(err)
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			return nil, err
		}
		switch kind {
		case frameWant:
			select {
			case want <- struct{}{}:
			default:
				return nil, c.gone(errFrame)
			}
		case frameData:
			if out == nil {
				return nil, c.gone(errFrame)
			}
			if full == nil {
				if _, full = out.Write(b); full != nil {
					send(frameCancel, nil) // the rest is read and dropped
				}
			}
		case frameNote:
			var n note
			if err := decode(b, &n); err != nil {
				return nil, c.gone(err)
			}
			if n.Code != nil && shown != nil {
				shown(*n.Code)
			}
			if n.Log != "" && c.Log != nil {
				c.Log(n.Log)
			}
		case frameAnswer:
			sending.Lock()
			answered = true
			source := broke
			sending.Unlock()
			var a answer
			if err := decode(b, &a); err != nil || a.ID != q.ID {
				return nil, c.gone(errFrame)
			}
			switch {
			case ctx.Err() != nil && a.Problem != nil:
				return nil, context.Cause(ctx)
			case source != nil:
				return nil, source
			case full != nil:
				return nil, full
			case a.Problem != nil:
				return nil, a.Problem
			}
			return &a, nil
		default:
			return nil, c.gone(errFrame)
		}
	}
}

//go:build !windows

package session

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Courier is the supervisor's side of Trusted Mode's long-lived network
// sandbox (D-078). Run a session with Params.Courier set, in its own
// goroutine; Do sends it one request at a time, and Close ends it, after
// which that session wipes the credential and cleans up as any other.
type Courier struct {
	Area    string // transfer repositories are made here; /workspace inside
	Objects string // the native repository's objects, read-only inside

	inR, inW, outR, outW *os.File
	rd                   *bufio.Reader
	mu                   sync.Mutex // one request at a time
	closed               atomic.Bool
}

// NewCourier makes the pipes for a courier.
func NewCourier(area, objects string) (*Courier, error) {
	c := &Courier{Area: area, Objects: objects}
	var err error
	if c.inR, c.inW, err = os.Pipe(); err != nil {
		return nil, err
	}
	if c.outR, c.outW, err = os.Pipe(); err != nil {
		c.inR.Close()
		c.inW.Close()
		return nil, err
	}
	c.rd = bufio.NewReaderSize(c.outR, 64<<10)
	return c, nil
}

func (c *Courier) check() error {
	for _, p := range []string{c.Area, c.Objects} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return errors.New("courier paths must be clean and absolute")
		}
	}
	if c.Area == c.Objects || strings.HasPrefix(c.Objects, c.Area+"/") || strings.HasPrefix(c.Area, c.Objects+"/") {
		return errors.New("the courier's area overlaps the native objects")
	}
	return nil
}

// sandboxClose closes the session's copies of the sandbox's ends, so Do
// sees the end once the sandbox is gone.
func (c *Courier) sandboxClose() error {
	c.inR.Close()
	c.outW.Close()
	return nil
}

// ErrCourierGone says the courier's session has ended.
var ErrCourierGone = errors.New("the signed-in GitHub sandbox has ended")

// Do runs request (a gitop.Request, fetch or push) in the transfer
// repository dir under Area and returns the helper's result line.
func (c *Courier) Do(dir string, request []byte) ([]byte, error) {
	if !gitop.ValidTransferName(dir) || len(request) > gitop.MaxRequestBytes {
		return nil, errors.New("courier: bad request")
	}
	line, err := json.Marshal(gitop.CourierRequest{Dir: dir, Request: request})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return nil, ErrCourierGone
	}
	if _, err := c.inW.Write(append(line, '\n')); err != nil {
		return nil, ErrCourierGone
	}
	out, err := gitop.ReadLine(c.rd, gitop.MaxResultBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCourierGone, err)
	}
	return out, nil
}

// Close ends the courier: its standard input ends, it exits, and its
// session cleans up. A request in progress fails. It does not wait for
// the session.
func (c *Courier) Close() error {
	c.closed.Store(true)
	c.inW.Close()
	c.outR.Close()
	return nil
}

package managed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
)

// Git talks to GitHub through its own fetch-pack and send-pack, as its
// HTTPS program drives them (git-remote-https; --stateless-rpc): each
// writes a request, gets the answer, and so on. Gitbox carries both
// between Git, which has no network and no credential, and the courier,
// which has no files (WINDOWS.md §6.1).

// transferLimit is how long one download or upload may take.
const transferLimit = 2 * time.Hour

// packets reads Git's packet lines.
type packets struct{ r *bufio.Reader }

var errPackets = errors.New("Git or GitHub sent something that is not their protocol")

// next returns the data of the next packet; nil is a flush packet.
func (p packets) next() ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(p.r, head[:]); err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(string(head[:]), 16, 16)
	switch {
	case err != nil || n > 0 && n < 4:
		return nil, errPackets
	case n == 0:
		return nil, nil
	}
	b := make([]byte, n-4)
	if _, err := io.ReadFull(p.r, b); err != nil {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

func packet(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

const flushPacket = "0000"

// request is one request of Git's: the data of packets up to a flush.
type request struct {
	p    packets
	rest []byte
	over bool
	err  error
}

func (r *request) Read(b []byte) (int, error) {
	for len(r.rest) == 0 {
		if r.over {
			return 0, io.EOF
		}
		d, err := r.p.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			r.err = err
			return 0, err
		}
		r.over, r.rest = d == nil, d
	}
	n := copy(b, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// refList is what GitHub has, from its answer for one service.
type refList struct {
	raw    []byte            // for fetch-pack and send-pack
	refs   map[string]string // full name -> commit
	order  []string
	head   string // the full name of the default branch; "" if GitHub names none
	caps   string
	hashed string // object format, "sha1" if not named
}

func parseRefs(b []byte, service string) (*refList, error) {
	p := packets{bufio.NewReader(bytes.NewReader(b))}
	if d, err := p.next(); err != nil || strings.TrimSuffix(string(d), "\n") != "# service="+service {
		return nil, errPackets
	}
	if d, err := p.next(); err != nil || d != nil {
		return nil, errPackets
	}
	l := &refList{refs: map[string]string{}, hashed: "sha1", raw: b[len(packet("# service="+service+"\n"))+len(flushPacket):]}
	for first := true; ; first = false {
		d, err := p.next()
		if err != nil {
			return nil, errPackets
		}
		if d == nil {
			return l, nil
		}
		line := strings.TrimSuffix(string(d), "\n")
		if first {
			line, l.caps, _ = strings.Cut(line, "\x00")
			for _, c := range strings.Fields(l.caps) {
				if h, ok := strings.CutPrefix(c, "symref=HEAD:"); ok {
					l.head = h
				}
				if f, ok := strings.CutPrefix(c, "object-format="); ok {
					l.hashed = f
				}
			}
		}
		id, name, ok := strings.Cut(line, " ")
		if !ok || !gitop.ValidID(id) {
			return nil, errPackets
		}
		if name == "capabilities^{}" || strings.HasSuffix(name, "^{}") {
			continue
		}
		if l.refs[name] == "" {
			l.order = append(l.order, name)
		}
		l.refs[name] = id
	}
}

// lister asks the courier; the rest of this file needs no more of it.
type lister interface {
	Git(ctx context.Context, r courier.GitRequest, body io.Reader, out io.Writer) error
}

func listRefs(ctx context.Context, c lister, service string) (*refList, error) {
	b := &capped{n: 64 << 20}
	if err := c.Git(ctx, courier.GitRequest{Service: service, Refs: true}, nil, b); err != nil {
		return nil, err
	}
	if b.over {
		return nil, errors.New("GitHub's list of branches is too large")
	}
	l, err := parseRefs(b.Bytes(), service)
	if err == nil && l.hashed != "sha1" {
		err = fmt.Errorf("this repository uses %s names for its commits, which Gitbox for Windows does not support", l.hashed)
	}
	return l, err
}

// relay runs git with args, which must be fetch-pack or send-pack with
// --stateless-rpc and --stdin, first gives it lines and the server's refs,
// and carries its requests to service and the answers back. It returns
// what Git writes at the end, and what it says on the side.
func (p *Project) relay(ctx context.Context, c lister, service string, refs *refList, lines []string, progress func(int64), args ...string) (out, said string, err error) {
	cmd := exec.Command(p.git, append(gitop.ManagedArgs(), args...)...)
	cmd.Dir = p.dir
	cmd.Env = winproc.Env(baseEnv(p.git), gitop.ManagedEnv(p.GitDir(), p.Folder)...)
	gitsIn, toGit, err := os.Pipe()
	if err != nil {
		return "", "", err
	}
	fromGit, gitsOut, err := os.Pipe()
	if err != nil {
		gitsIn.Close()
		toGit.Close()
		return "", "", err
	}
	errb := &capped{n: gitop.MaxDetailBytes}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = gitsIn, gitsOut, errb

	type end struct {
		out  []byte
		lost bool // Git ended, or its pipes: Git says why
		err  error
	}
	done := make(chan end, 1)
	go func() {
		out, lost, err := carry(ctx, c, service, toGit, fromGit, refs, lines, progress)
		// If something went wrong, Git ends when its pipes do.
		toGit.Close()
		fromGit.Close()
		done <- end{out, lost, err}
	}()
	rerr := winproc.Run(ctx, cmd, transferLimit)
	gitsIn.Close()
	gitsOut.Close() // the last lines are read up to here
	e := <-done
	said = strings.TrimSpace(errb.String())
	switch {
	case e.err != nil && ctx.Err() != nil:
		return "", said, context.Cause(ctx)
	case e.err != nil && (!e.lost || rerr == nil):
		return "", said, e.err
	case rerr != nil:
		return string(e.out), said, fmt.Errorf("git %s: %w: %s", args[0], rerr, said)
	}
	return string(e.out), said, nil
}

func carry(ctx context.Context, c lister, service string, git io.WriteCloser, fromGit io.Reader, refs *refList, lines []string, progress func(int64)) (out []byte, lost bool, err error) {
	var first bytes.Buffer
	for _, l := range lines {
		first.WriteString(packet(l + "\n"))
	}
	first.WriteString(flushPacket)
	first.Write(refs.raw)
	if _, err := git.Write(first.Bytes()); err != nil {
		return nil, true, err
	}
	p := packets{bufio.NewReaderSize(fromGit, 128<<10)}
	counted := &counter{w: git, said: progress}
	for {
		r := &request{p: p}
		// One byte tells a request from the end, which is an empty one.
		one := make([]byte, 1)
		n, err := r.Read(one)
		if err == io.EOF {
			git.Close()
			out, err := io.ReadAll(io.LimitReader(p.r, gitop.MaxDetailBytes))
			return out, false, err
		}
		if err != nil {
			return nil, true, err
		}
		if err := c.Git(ctx, courier.GitRequest{Service: service}, io.MultiReader(bytes.NewReader(one[:n]), r), counted); err != nil {
			return nil, r.err != nil || counted.err != nil, err
		}
	}
}

// counter tells how many bytes went through, not more often than a person
// can read it.
type counter struct {
	w    io.Writer
	said func(int64)
	n    int64
	last time.Time
	err  error
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.err = err
	c.n += int64(n)
	if c.said != nil && time.Since(c.last) > 200*time.Millisecond {
		c.last = time.Now()
		c.said(c.n)
	}
	return n, err
}

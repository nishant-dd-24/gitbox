// Package courier is the one part of Gitbox on Windows that holds the
// GitHub credential (WINDOWS.md §6.1): a process of its own, `gitbox
// __courier`, alone in an AppContainer, whose memory, threads and token no
// other program of the user's can open. The rest of Gitbox asks it over a
// pair of pipes. No question gets the credential back out, and none can
// name another server than GitHub.
//
// One question is asked at a time. Everything on the pipes is a frame:
// four bytes of length, one byte of kind, and so many bytes. A question
// may have a body, which the courier takes piece by piece as it needs it,
// so that it can always hear that a question is withdrawn.
package courier

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Version is the protocol version, which both sides must have: they are
// the same program, so another one means that something else answers.
const Version = 1

// maxFrame is the most that one frame holds, pieceSize the most that
// Gitbox puts into one piece of a body.
const (
	maxFrame  = 1 << 20
	pieceSize = 256 << 10
)

// Kinds of frames.
const (
	frameAsk    = 'Q' // to the courier: a question (JSON)
	frameCancel = 'C' // to the courier: the question is withdrawn; its answer still comes
	frameWant   = 'W' // from the courier: the next piece of the question's body
	frameData   = 'D' // a piece of a body, either way
	frameEnd    = 'E' // to the courier: the question's body is over
	frameNote   = 'N' // from the courier: news before the answer (JSON)
	frameAnswer = 'A' // from the courier: the answer (JSON), after all of its body
)

var errFrame = errors.New("the courier's pipe carries something that does not belong there")

// frames writes whole frames, also when two goroutines do.
type frames struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frames) send(kind byte, b []byte) error {
	if len(b) > maxFrame {
		return fmt.Errorf("a frame of %d bytes is too large", len(b))
	}
	buf := make([]byte, 5, 5+len(b))
	binary.BigEndian.PutUint32(buf, uint32(len(b)))
	buf[4] = kind
	buf = append(buf, b...)
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.w.Write(buf)
	return err
}

func (f *frames) json(kind byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return f.send(kind, b)
}

func readFrame(r io.Reader) (kind byte, b []byte, err error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[:4])
	if n > maxFrame {
		return 0, nil, errFrame
	}
	b = make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return head[4], b, nil
}

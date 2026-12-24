package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

// Typing is text that somebody typed into the editor and never saved, as
// the last copy of an earlier session has it. Windows may have shut down
// meanwhile, and nobody was asked whether to save.
type Typing struct {
	Session, Copy string
	Time          time.Time
	Files         []string

	kept []*recovery.Entry
}

// still is t with only what the project's files lack, or nil.
func (p *Project) still(t Typing) *Typing {
	t.kept = slices.DeleteFunc(slices.Clone(t.kept), func(e *recovery.Entry) bool { return !p.lacks(e, t.Time) })
	if len(t.kept) == 0 {
		return nil
	}
	t.Files = nil
	for _, e := range t.kept {
		t.Files = append(t.Files, e.Path)
	}
	return &t
}

// Typing is the newest that the project's files still lack, or nil. It is
// quick: earlier sessions make no more copies.
func (s *Session) Typing() *Typing {
	s.typedLock.Lock()
	defer s.typedLock.Unlock()
	for len(s.typed) > 0 {
		if t := s.Project.still(s.typed[0]); t != nil {
			return t
		}
		s.typed = s.typed[1:]
	}
	return nil
}

// typings are those of every session but now, newest first, and which
// sessions there are copies of. A file that was saved after the copy is
// not among them: its owner went on, with that text or without it.
func (p *Project) typings(st *recovery.Store, now string) (left []Typing, known map[string]bool, err error) {
	all, err := st.List()
	if err != nil {
		return nil, nil, err
	}
	known = map[string]bool{}
	var last []*recovery.Manifest // of each session, newest first
	for _, i := range slices.Backward(all) {
		if i.Manifest == nil || i.Session == now || known[i.Session] {
			continue
		}
		known[i.Session] = true
		last = append(last, i.Manifest)
	}
	done := p.typingDone()
	seen := map[string]bool{}
	for _, m := range last {
		t := Typing{Session: m.Session, Copy: m.ID, Time: m.Created}
		for i := range m.Files {
			e := &m.Files[i]
			if !e.Unsaved || e.Type != "file" || seen[e.Path] {
				continue
			}
			seen[e.Path] = true
			t.kept = append(t.kept, e)
		}
		if t := p.still(t); t != nil && m.Created.After(done) {
			left = append(left, *t)
		}
	}
	return left, known, nil
}

// lacks is whether the file on the disk is older than at and is not e.
func (p *Project) lacks(e *recovery.Entry, at time.Time) bool {
	if link, err := fsafe.LinkOnTheWay(p.Folder, e.Path); err != nil || link {
		return false
	}
	name := filepath.Join(p.Folder, filepath.FromSlash(e.Path))
	fi, err := os.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true
	case err != nil || !fi.Mode().IsRegular() || fi.ModTime().After(at):
		return false
	case fi.Size() != e.Size:
		return true
	}
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, e.Size+1)); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) != e.Blob
}

// PutBack writes the typing in the copy id into the project's files, which
// are copied first. Nothing may be unsaved in an editor.
func (s *Session) PutBack(ctx context.Context, id string) error {
	s.Runner.writing.Lock()
	defer s.Runner.writing.Unlock()
	if s.Runner.over {
		return ErrEnded
	}
	t := s.Typing()
	if t == nil || t.Copy != id {
		return errNoTyping
	}
	if err := s.Copies.BeforeWrite(ctx, "put-back"); err != nil {
		return fmt.Errorf("%w: %v", ErrNoCopy, err)
	}
	// All of it lies beside the files before the first one is replaced.
	var ready [][2]string
	defer func() {
		for _, r := range ready {
			os.Remove(r[0])
		}
	}()
	for _, e := range t.kept {
		text, ok, err := s.Copies.Store.ReadBlob(e, recovery.DefaultMaxFileBytes)
		if err == nil && !ok {
			err = errors.New("it is too large")
		}
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		name := filepath.Join(s.Project.Folder, filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(name), ".gitbox-*.tmp")
		if err != nil {
			return err
		}
		ready = append(ready, [2]string{f.Name(), name})
		_, err = f.Write(text)
		if err = errors.Join(err, f.Close()); err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
	}
	for _, r := range ready {
		if err := os.Rename(r[0], r[1]); err != nil {
			return err
		}
	}
	s.answered()
	return nil
}

// answered has the next backup look at GitHub: the one with the typing is
// of no more use there.
func (s *Session) answered() {
	if s.Backups != nil {
		s.Backups.todo()
	}
	poke(s.soon)
}

var errNoTyping = &GiveUp{What: "There is no such text any more.", Safe: "Nothing was changed.", Next: "Look at the project again: it may have been saved meanwhile."}

// GiveUp is a refusal in words (app.Explained).
type GiveUp struct{ What, Safe, Next string }

func (e *GiveUp) Error() string                    { return e.What }
func (e *GiveUp) Plain() (what, safe, next string) { return e.What, e.Safe, e.Next }

// typingFile says up to when typing is not offered any more.
const typingFile = "typing.json"

type typingRecord struct {
	Done time.Time `json:"done"`
}

// LeaveTyping has t and what is older offered no more. The copies stay.
func (s *Session) LeaveTyping(t *Typing) error {
	b, err := json.Marshal(typingRecord{t.Time})
	if err != nil {
		return err
	}
	if err := s.Project.replace(typingFile, b); err != nil {
		return err
	}
	s.typedLock.Lock()
	s.typed = nil
	s.typedLock.Unlock()
	s.answered()
	return nil
}

func (p *Project) typingDone() time.Time {
	f, err := fsafe.OpenFile(filepath.Join(p.dir, typingFile), os.O_RDONLY, 0)
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	var r typingRecord
	if json.NewDecoder(io.LimitReader(f, maxRecord)).Decode(&r) != nil {
		return time.Time{}
	}
	return r.Done
}

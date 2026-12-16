// Package activity keeps each workspace's activity history (addendum §8;
// PLAN 14.4; D-063): what was done, when, on which branch and files,
// whether it stayed on this computer or reached GitHub, and how far it
// can be undone. It is a local, private, append-only file per workspace
// in Gitbox's state directory, never mounted into a sandbox.
//
// Reversibility is stated conservatively: "yes" only where Gitbox kept
// what is needed to put things back exactly; "partly" where it can be
// undone but not everything comes back, or others may already have it;
// "no" where it cannot.
package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

// Where an operation took effect.
const (
	Local  = "local"  // this computer only
	GitHub = "github" // it reached GitHub
)

// How far it can be undone.
const (
	Reversible = "yes"
	Partly     = "partly"
	No         = "no"
)

// Limits. A history past maxBytes is cut to its newest entries: at most
// keep of them, in at most half of maxBytes. Tests make them smaller.
const (
	MaxFiles    = 20
	maxField    = 300
	maxLineSize = 64 << 10
)

var (
	maxBytes int64 = 2 << 20
	keep           = 2000
)

// Entry is one thing that happened.
type Entry struct {
	Time       time.Time `json:"time"`
	Op         string    `json:"op"`      // the catalogue's ID (app.Lookup)
	Summary    string    `json:"summary"` // one plain sentence
	Branch     string    `json:"branch,omitempty"`
	Files      []string  `json:"files,omitempty"` // at most MaxFiles
	MoreFiles  int       `json:"more_files,omitempty"`
	Where      string    `json:"where"`
	Reversible string    `json:"reversible"`
	Undo       string    `json:"undo,omitempty"` // how, in plain words; why not, for No
	Before     string    `json:"before,omitempty"`
	After      string    `json:"after,omitempty"`
	// Stopped: it stopped part-way (at conflicts) and is still in
	// progress.
	Stopped bool `json:"stopped,omitempty"`
}

var (
	keyRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	opRe  = regexp.MustCompile(`^[a-z][a-z-]{0,31}$`)
	idRe  = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})?$`)
)

// Check validates e and cuts long fields, so one entry is one bounded
// line.
func (e *Entry) Check() error {
	if !opRe.MatchString(e.Op) {
		return fmt.Errorf("activity: bad operation %q", e.Op)
	}
	switch e.Where {
	case Local, GitHub:
	default:
		return fmt.Errorf("activity: bad place %q", e.Where)
	}
	switch e.Reversible {
	case Reversible, Partly, No:
	default:
		return fmt.Errorf("activity: bad reversibility %q", e.Reversible)
	}
	if e.Reversible == No && e.Undo == "" {
		return errors.New("activity: an entry that cannot be undone says why")
	}
	if e.Summary == "" || e.Time.IsZero() {
		return errors.New("activity: an entry needs a summary and a time")
	}
	if !idRe.MatchString(e.Before) || !idRe.MatchString(e.After) {
		return errors.New("activity: bad commit id")
	}
	if e.MoreFiles < 0 {
		return errors.New("activity: bad file count")
	}
	if len(e.Files) > MaxFiles {
		e.MoreFiles += len(e.Files) - MaxFiles
		e.Files = e.Files[:MaxFiles]
	}
	for i := range e.Files {
		e.Files[i] = cut(e.Files[i])
	}
	e.Summary, e.Branch, e.Undo = cut(e.Summary), cut(e.Branch), cut(e.Undo)
	return nil
}

func cut(s string) string {
	if len(s) <= maxField {
		return s
	}
	r := []rune(s[:maxField])
	if len(r) > 0 && r[len(r)-1] == '�' {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// Log is one workspace's history.
type Log struct{ path string }

// Open returns the history of the workspace key (its directory name)
// under stateDir, creating the private directory it lives in.
func Open(stateDir, key string) (*Log, error) {
	if !keyRe.MatchString(key) || key == "." || key == ".." {
		return nil, fmt.Errorf("activity: bad workspace name %q", key)
	}
	return open(stateDir, "activity", key)
}

var trustedKeyRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TrustedDir holds the histories of repositories on this computer
// (Trusted Mode, D-075's key), apart from every workspace's.
const TrustedDir = "activity-trusted"

// OpenTrusted returns the history of a Trusted repository, by the key
// its recovery store has, creating the private directory it lives in.
func OpenTrusted(stateDir, key string) (*Log, error) {
	if !trustedKeyRe.MatchString(key) {
		return nil, fmt.Errorf("activity: bad repository key %q", key)
	}
	return open(stateDir, TrustedDir, key)
}

func open(stateDir, sub, key string) (*Log, error) {
	dir := filepath.Join(stateDir, sub)
	if err := privateDir(stateDir, 0o022); err != nil {
		return nil, err
	}
	if err := privateDir(dir, 0o077); err != nil {
		return nil, err
	}
	return &Log{path: filepath.Join(dir, key+".jsonl")}, nil
}

// privateDir makes p if needed and checks that it is a directory of
// yours with none of the bits in deny.
func privateDir(p string, deny os.FileMode) error {
	if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("activity: %w", err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&deny != 0 {
		return fmt.Errorf("activity: %s is not a private directory of yours", p)
	}
	return nil
}

// Path is the history file.
func (l *Log) Path() string { return l.path }

func (l *Log) open(flag int) (*os.File, error) {
	f, err := os.OpenFile(l.path, flag|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("activity: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("activity: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.Mode().IsRegular() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0 {
		f.Close()
		return nil, fmt.Errorf("activity: %s is not a private file of yours", l.path)
	}
	return f, nil
}

// Add appends e, under a lock, and cuts the history to its newest
// entries once it passes maxBytes.
func (l *Log) Add(e Entry) error {
	if err := e.Check(); err != nil {
		return err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := l.lockCurrent()
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	fi, err := f.Stat()
	if err != nil || fi.Size() <= maxBytes {
		return nil
	}
	return l.trim(f)
}

// lockCurrent opens the history for appending and locks it. A trim by
// another process replaces the file; one locked after that is the old
// file, so it is opened again.
func (l *Log) lockCurrent() (*os.File, error) {
	for i := 0; i < 5; i++ {
		f, err := l.open(os.O_RDWR | os.O_CREATE | os.O_APPEND)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, fmt.Errorf("activity: lock: %w", err)
		}
		a, err1 := f.Stat()
		b, err2 := os.Lstat(l.path)
		if err1 == nil && err2 == nil && os.SameFile(a, b) {
			return f, nil
		}
		f.Close()
	}
	return nil, errors.New("activity: the history file keeps changing")
}

// trim keeps the newest entries, at most keep of them in at most half
// of maxBytes; f is open and locked.
func (l *Log) trim(f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	lines, _ := readLines(f)
	start, size := len(lines), int64(0)
	for start > 0 && len(lines)-start < keep && size+int64(len(lines[start-1]))+1 <= maxBytes/2 {
		start--
		size += int64(len(lines[start])) + 1
	}
	lines = lines[start:]
	tmp, err := os.CreateTemp(filepath.Dir(l.path), ".activity-*")
	if err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	w := bufio.NewWriter(tmp)
	for _, ln := range lines {
		w.Write(ln)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	if err := os.Rename(tmp.Name(), l.path); err != nil {
		return fmt.Errorf("activity: %w", err)
	}
	ok = true
	return nil
}

// readLines returns the non-empty lines of r; a line over maxLineSize
// is dropped and counted.
func readLines(r io.Reader) ([][]byte, int) {
	var out [][]byte
	bad := 0
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			bad++
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			if err != nil {
				break
			}
			continue
		}
		if t := bytes.TrimSpace(line); len(t) > 0 && len(t) <= maxLineSize {
			out = append(out, append([]byte(nil), t...))
		} else if len(t) > maxLineSize {
			bad++
		}
		if err != nil {
			break
		}
	}
	return out, bad
}

// List returns the newest limit entries (all for limit <= 0), newest
// first, and how many lines could not be read. A missing history is
// empty.
func (l *Log) List(limit int) ([]Entry, int, error) {
	f, err := l.open(os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		return nil, 0, fmt.Errorf("activity: lock: %w", err)
	}
	lines, bad := readLines(f)
	var out []Entry
	for i := len(lines) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		var e Entry
		if err := json.Unmarshal(lines[i], &e); err != nil || e.Check() != nil {
			bad++
			continue
		}
		out = append(out, e)
	}
	return out, bad, nil
}

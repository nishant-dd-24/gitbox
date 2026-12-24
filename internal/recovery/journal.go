package recovery

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// The session journal (D-045; PLAN 9.10) lets the next start tell a
// session that ended from one that was interrupted: a killed supervisor,
// a crash, a power loss. Each session appends to
// <state>/sessions/<session>.journal and holds an exclusive flock on it
// while it lives. A journal with no end record whose lock is free belongs
// to an interrupted session.
//
// Each record is a 4-byte big-endian payload length, the payload's
// CRC-32C (4 bytes, big-endian) and the payload, a JSON object. Every
// append is fsynced. A record cut short by a crash, or whose checksum
// does not match, ends the journal: what came before it still counts.

// Journal record types.
const (
	JournalStart    = "session-start"
	JournalSnapshot = "snapshot-written"
	JournalEnd      = "session-end"
)

// Values of Record.Outcome in an end record.
const (
	EndClean = "clean" // every cleanup step finished
	EndDirty = "dirty" // cleanup was incomplete; the next start sweeps
)

const maxRecordBytes = 64 << 10

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Record is one journal entry.
type Record struct {
	Type     string    `json:"type"`
	Time     time.Time `json:"time"`
	Repo     string    `json:"repo,omitempty"`     // start
	BootID   string    `json:"boot_id,omitempty"`  // start
	PID      int       `json:"pid,omitempty"`      // start: the supervisor
	Mode     string    `json:"mode,omitempty"`     // start: isolated or trusted (D-071); empty before modes, which was isolated
	Snapshot string    `json:"snapshot,omitempty"` // snapshot-written
	Outcome  string    `json:"outcome,omitempty"`  // end
	Problem  string    `json:"problem,omitempty"`  // end: what went wrong, for EndDirty
}

// Journal is a live session's journal.
type Journal struct {
	f       *os.File
	path    string
	session string
}

// JournalDir is where journals live under the state directory.
func JournalDir(stateDir string) string { return filepath.Join(stateDir, "sessions") }

// OpenJournal creates the journal of a new session and locks it.
func OpenJournal(stateDir, session string) (*Journal, error) {
	if !sessionRe.MatchString(session) {
		return nil, fmt.Errorf("journal: bad session id %q", session)
	}
	dir := JournalDir(stateDir)
	for _, d := range []string{stateDir, dir} {
		if err := ensurePrivateDir(d); err != nil {
			return nil, err
		}
	}
	p := filepath.Join(dir, session+".journal")
	f, err := fsafe.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	if err := fsafe.TryLock(f); err != nil {
		f.Close()
		os.Remove(p)
		return nil, fmt.Errorf("journal: lock: %w", err)
	}
	if err := fsafe.SyncDir(dir); err != nil {
		f.Close()
		os.Remove(p)
		return nil, err
	}
	return &Journal{f: f, path: p, session: session}, nil
}

// Append writes r and waits for it to reach the disk.
func (j *Journal) Append(r Record) error {
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	b, err := encodeRecord(r)
	if err != nil {
		return err
	}
	if _, err := j.f.Write(b); err != nil {
		return fmt.Errorf("journal: %w", err)
	}
	if err := j.f.Sync(); err != nil {
		return fmt.Errorf("journal: %w", err)
	}
	return nil
}

// End records how the session ended and releases the journal. A clean
// end removes the journal: nothing is left to reconcile.
func (j *Journal) End(outcome string) error { return j.end(outcome, "") }

// EndWith is End for a session that could not finish, and says why.
func (j *Journal) EndWith(problem string) error {
	const enough = 1000
	if len(problem) > enough {
		problem = strings.ToValidUTF8(problem[:enough], "")
	}
	return j.end(EndDirty, problem)
}

func (j *Journal) end(outcome, problem string) error {
	err := j.Append(Record{Type: JournalEnd, Outcome: outcome, Problem: problem})
	if err == nil && outcome == EndClean {
		if rerr := os.Remove(j.path); rerr != nil {
			err = fmt.Errorf("journal: %w", rerr)
		}
	}
	return errors.Join(err, j.f.Close())
}

// Discard closes and removes a journal that could not be started.
func (j *Journal) Discard() error {
	return errors.Join(j.f.Close(), os.Remove(j.path))
}

func encodeRecord(r Record) ([]byte, error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if len(payload) > maxRecordBytes {
		return nil, errors.New("journal: record too large")
	}
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(b[4:8], crc32.Checksum(payload, crcTable))
	return append(b, payload...), nil
}

// ReadJournal returns the records of r up to the end or to the first
// record that is cut short or fails its checksum; torn is true then.
func ReadJournal(r io.Reader) (recs []Record, torn bool, err error) {
	br := bufio.NewReader(r)
	for {
		var hdr [8]byte
		n, err := io.ReadFull(br, hdr[:])
		if err == io.EOF && n == 0 {
			return recs, false, nil
		}
		if err != nil {
			return recs, true, nil
		}
		size := binary.BigEndian.Uint32(hdr[0:4])
		if size == 0 || size > maxRecordBytes {
			return recs, true, nil
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(br, payload); err != nil {
			return recs, true, nil
		}
		if crc32.Checksum(payload, crcTable) != binary.BigEndian.Uint32(hdr[4:8]) {
			return recs, true, nil
		}
		var rec Record
		dec := json.NewDecoder(strings.NewReader(string(payload)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil {
			return recs, true, nil
		}
		recs = append(recs, rec)
	}
}

// Interrupted describes a session whose journal has no end record and
// whose supervisor no longer holds it.
type Interrupted struct {
	Session   string
	Repo      string
	Mode      string // "isolated" or "trusted"; empty in journals from before modes
	Started   time.Time
	BootID    string
	Snapshots []string // snapshot ids it recorded, oldest first
	// Dirty: the session recorded an end with incomplete cleanup.
	Dirty bool
	// Problem is why, when it said so (EndWith).
	Problem string
	// Torn: the journal ended in a damaged record (a crash mid-write).
	Torn bool
	path string
}

// SameBoot reports whether the session ran during the current boot.
func (i Interrupted) SameBoot(current string) bool { return i.BootID != "" && i.BootID == current }

// ScanJournals returns the sessions under stateDir that ended without a
// clean end record and are not running. Journals of clean ends that were
// not removed are removed. Live journals are left alone.
func ScanJournals(stateDir string) ([]Interrupted, error) {
	dir := JournalDir(stateDir)
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(dir); err != nil {
		return nil, err
	}
	var out []Interrupted
	for _, e := range ents {
		session, ok := strings.CutSuffix(e.Name(), ".journal")
		if !ok || !sessionRe.MatchString(session) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		i, live, err := inspectJournal(p, session)
		if err != nil {
			return out, err
		}
		if live || i == nil {
			continue
		}
		out = append(out, *i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Started.Before(out[b].Started) })
	return out, nil
}

func inspectJournal(p, session string) (*Interrupted, bool, error) {
	f, err := fsafe.OpenFile(p, os.O_RDONLY|fsafe.NonBlock, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil // ended meanwhile
		}
		return nil, false, fmt.Errorf("journal %s: %w", session, err)
	}
	defer f.Close()
	fi, err := fsafe.Fstat(f)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, fmt.Errorf("journal %s is not a regular file", session)
	}
	if !fi.Mine {
		return nil, false, fmt.Errorf("journal %s is not owned by you", session)
	}
	// A shared lock is refused while the session holds its exclusive
	// one: the supervisor is alive. The lock is released on any exit,
	// including SIGKILL, so a free lock means the supervisor is gone.
	if err := fsafe.TryRLock(f); err != nil {
		if errors.Is(err, fsafe.ErrLocked) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("journal %s: lock: %w", session, err)
	}
	recs, torn, err := ReadJournal(io.LimitReader(f, 16<<20))
	if err != nil {
		return nil, false, err
	}
	i := &Interrupted{Session: session, Torn: torn, path: p}
	for _, r := range recs {
		switch r.Type {
		case JournalStart:
			i.Repo, i.Mode, i.Started, i.BootID = r.Repo, r.Mode, r.Time, r.BootID
		case JournalSnapshot:
			if snapshotRe.MatchString(r.Snapshot) {
				i.Snapshots = append(i.Snapshots, r.Snapshot)
			}
		case JournalEnd:
			if r.Outcome == EndClean {
				os.Remove(p)
				return nil, false, nil
			}
			i.Dirty, i.Problem = true, r.Problem
		}
	}
	if i.Started.IsZero() {
		i.Started = fi.ModTime().UTC()
	}
	return i, false, nil
}

// Resolve removes an interrupted session's journal once the next start
// has dealt with it. It refuses if the session has come back to life.
func (i Interrupted) Resolve() error {
	f, err := fsafe.OpenFile(i.path, os.O_RDONLY|fsafe.NonBlock, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("journal %s: %w", i.Session, err)
	}
	defer f.Close()
	if err := fsafe.TryLock(f); err != nil {
		return fmt.Errorf("journal %s: in use: %w", i.Session, err)
	}
	if err := os.Remove(i.path); err != nil {
		return fmt.Errorf("journal %s: %w", i.Session, err)
	}
	return fsafe.SyncDir(filepath.Dir(i.path))
}

package recovery

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

const (
	sessA = "0123456789abcdef"
	sessB = "fedcba9876543210"
	snap1 = "20261215T120000Z-0a0b0c0d"
)

func TestJournalCleanEndRemovesIt(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	j, err := OpenJournal(state, sessA)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Append(Record{Type: JournalStart, Repo: "o/r", BootID: "b"}); err != nil {
		t.Fatal(err)
	}
	// Live: the scan leaves it alone.
	if got, err := ScanJournals(state); err != nil || len(got) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := j.End(EndClean); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(JournalDir(state), sessA+".journal")); !os.IsNotExist(err) {
		t.Fatalf("journal left: %v", err)
	}
	if _, err := OpenJournal(state, "not-a-session"); err == nil {
		t.Fatal("bad id accepted")
	}
}

// A supervisor that dies holds no lock: its journal, with no end record,
// is an interrupted session, with the snapshots it recorded.
func TestJournalInterrupted(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	j, err := OpenJournal(state, sessA)
	if err != nil {
		t.Fatal(err)
	}
	j.Append(Record{Type: JournalStart, Repo: "o/r", Mode: "isolated", BootID: "boot-1"})
	j.Append(Record{Type: JournalSnapshot, Snapshot: snap1})
	j.Append(Record{Type: JournalSnapshot, Snapshot: "../../etc"})
	j.f.Close() // killed: no end record, lock released

	got, err := ScanJournals(state)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	i := got[0]
	if i.Session != sessA || i.Repo != "o/r" || i.Mode != "isolated" || i.Torn || i.Dirty || len(i.Snapshots) != 1 || i.Snapshots[0] != snap1 {
		t.Fatalf("%+v", i)
	}
	if !i.SameBoot("boot-1") || i.SameBoot("boot-2") || (Interrupted{}).SameBoot("") {
		t.Fatal("boot comparison")
	}
	if err := i.Resolve(); err != nil {
		t.Fatal(err)
	}
	if got, _ := ScanJournals(state); len(got) != 0 {
		t.Fatalf("resolved journal still listed: %+v", got)
	}
}

func TestJournalResolveRefusesLiveSession(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	dead, _ := OpenJournal(state, sessA)
	dead.Append(Record{Type: JournalStart, Repo: "o/r"})
	dead.f.Close()
	got, _ := ScanJournals(state)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	// The same id cannot be live again (ids are random), but a journal
	// that someone holds must never be removed.
	f, _ := os.Open(got[0].path)
	defer f.Close()
	if err := lockEx(f); err != nil {
		t.Fatal(err)
	}
	if err := got[0].Resolve(); err == nil {
		t.Fatal("removed a locked journal")
	}
}

func TestJournalTornAndDirty(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	j, _ := OpenJournal(state, sessA)
	j.Append(Record{Type: JournalStart, Repo: "o/r"})
	j.Append(Record{Type: JournalSnapshot, Snapshot: snap1})
	// A crash in the middle of the next append.
	b, _ := encodeRecord(Record{Type: JournalSnapshot, Snapshot: "20261215T130000Z-0a0b0c0e"})
	j.f.Write(b[:len(b)-3])
	j.f.Close()

	k, _ := OpenJournal(state, sessB)
	k.Append(Record{Type: JournalStart, Repo: "o/s"})
	k.End(EndDirty)

	got, err := ScanJournals(state)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	by := map[string]Interrupted{got[0].Session: got[0], got[1].Session: got[1]}
	if a := by[sessA]; !a.Torn || len(a.Snapshots) != 1 {
		t.Fatalf("%+v", a)
	}
	if b := by[sessB]; !b.Dirty || b.Torn {
		t.Fatalf("%+v", b)
	}
}

func TestReadJournalRejectsDamage(t *testing.T) {
	var buf bytes.Buffer
	for _, r := range []Record{{Type: JournalStart}, {Type: JournalSnapshot, Snapshot: snap1}} {
		b, _ := encodeRecord(r)
		buf.Write(b)
	}
	good := buf.Bytes()
	recs, torn, err := ReadJournal(bytes.NewReader(good))
	if err != nil || torn || len(recs) != 2 {
		t.Fatalf("%+v %v %v", recs, torn, err)
	}
	flipped := append([]byte(nil), good...)
	flipped[len(flipped)-2] ^= 1 // in the second payload
	recs, torn, _ = ReadJournal(bytes.NewReader(flipped))
	if !torn || len(recs) != 1 {
		t.Fatalf("checksum not checked: %+v", recs)
	}
	huge := []byte{0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0}
	if recs, torn, _ = ReadJournal(bytes.NewReader(huge)); !torn || len(recs) != 0 {
		t.Fatal("oversized length accepted")
	}
	unknown, _ := encodeRecord(Record{Type: JournalStart})
	unknown = bytes.Replace(unknown, []byte(`"type"`), []byte(`"tipe"`), 1)
	if recs, torn, _ = ReadJournal(bytes.NewReader(unknown)); !torn {
		t.Fatalf("record with a changed payload accepted: %+v", recs)
	}
}

func TestJournalDirMustBePrivate(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := fsafe.MkdirAll(JournalDir(state)); err != nil {
		t.Fatal(err)
	}
	fsafetest.Allow(t, JournalDir(state), fsafe.Read)
	if _, err := OpenJournal(state, sessA); err == nil {
		t.Fatal("journal created in a directory others can read")
	}
	if _, err := ScanJournals(state); err == nil {
		t.Fatal("scan trusted a directory others can write")
	}
}

func lockEx(f *os.File) error { return fsafe.TryLock(f) }

// A session that could not finish says why, and the next start reads it.
func TestJournalEndWith(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	j, err := OpenJournal(state, "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	j.Append(Record{Type: JournalStart, Repo: "octo/x"})
	if err := j.EndWith("the disk is full" + strings.Repeat("ü", 1000)); err != nil {
		t.Fatal(err)
	}
	got, err := ScanJournals(state)
	if err != nil || len(got) != 1 || !got[0].Dirty || !strings.HasPrefix(got[0].Problem, "the disk is full") || len(got[0].Problem) > 1000 || !utf8.ValidString(got[0].Problem) {
		t.Fatalf("%+v %v", got, err)
	}
}

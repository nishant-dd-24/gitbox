package activity

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func entry(i int) Entry {
	return Entry{Time: time.Unix(int64(1700000000+i), 0).UTC(), Op: "save", Summary: "Saved a checkpoint", Branch: "main",
		Where: Local, Reversible: Reversible, Undo: "gitbox git R revert"}
}

func TestAddList(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	l, err := Open(state, "octo")
	if err != nil {
		t.Fatal(err)
	}
	if got, bad, err := l.List(0); err != nil || len(got) != 0 || bad != 0 {
		t.Fatalf("empty: %v %d %v", got, bad, err)
	}
	for i := 0; i < 5; i++ {
		if err := l.Add(entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	got, bad, err := l.List(3)
	if err != nil || bad != 0 || len(got) != 3 || got[0].Time.Unix() != 1700000004 || got[2].Time.Unix() != 1700000002 {
		t.Fatalf("%+v %d %v", got, bad, err)
	}
	for _, p := range []string{state, filepath.Join(state, "activity")} {
		fsafetest.CheckPrivate(t, p)
	}
	fsafetest.CheckPrivate(t, l.Path())
	// A damaged line is skipped and counted, the rest still read.
	f, _ := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("{not json\n" + `{"op":"save","where":"moon"}` + "\n")
	f.Close()
	l.Add(entry(9))
	got, bad, _ = l.List(0)
	if len(got) != 6 || bad != 2 || got[0].Time.Unix() != 1700000009 {
		t.Fatalf("%d %d", len(got), bad)
	}
}

func TestCheck(t *testing.T) {
	bad := map[string]func(*Entry){
		"op":       func(e *Entry) { e.Op = "../x" },
		"where":    func(e *Entry) { e.Where = "moon" },
		"rev":      func(e *Entry) { e.Reversible = "maybe" },
		"no why":   func(e *Entry) { e.Reversible, e.Undo = No, "" },
		"summary":  func(e *Entry) { e.Summary = "" },
		"time":     func(e *Entry) { e.Time = time.Time{} },
		"commit":   func(e *Entry) { e.Before = "HEAD~1" },
		"negative": func(e *Entry) { e.MoreFiles = -1 },
	}
	for name, f := range bad {
		e := entry(0)
		f(&e)
		if e.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	e := entry(0)
	for i := 0; i < 30; i++ {
		e.Files = append(e.Files, strings.Repeat("é", 400))
	}
	e.After = strings.Repeat("a", 40)
	if err := e.Check(); err != nil {
		t.Fatal(err)
	}
	if len(e.Files) != MaxFiles || e.MoreFiles != 10 || len(e.Files[0]) > maxField+4 || !strings.HasSuffix(e.Files[0], "…") ||
		strings.ContainsRune(e.Files[0], '�') {
		t.Fatalf("%d %d %q", len(e.Files), e.MoreFiles, e.Files[0][:10])
	}
}

// stateDir is a state directory as Gitbox makes it, private whatever the
// umask is.
func stateDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func mustOpen(t *testing.T, state, key string) *Log {
	t.Helper()
	l, err := Open(state, key)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestOpenRefuses(t *testing.T) {
	state := stateDir(t)
	for _, k := range []string{"", ".", "..", "a/b", "../x"} {
		if _, err := Open(state, k); err == nil {
			t.Errorf("%q accepted", k)
		}
	}
	// A history someone else could write is not used.
	l := mustOpen(t, state, "w")
	l.Add(entry(0))
	fsafetest.Allow(t, l.Path(), fsafe.Read|fsafe.Write)
	if err := l.Add(entry(1)); err == nil {
		t.Fatal("shared file written")
	}
	if _, _, err := l.List(0); err == nil {
		t.Fatal("shared file read")
	}
	os.Remove(l.Path())
	fsafetest.Link(t, t.TempDir(), l.Path())
	if err := l.Add(entry(1)); err == nil {
		t.Fatal("link followed")
	}
	fsafetest.Allow(t, filepath.Join(state, "activity"), fsafe.Read)
	if _, err := Open(state, "w"); err == nil {
		t.Fatal("shared directory used")
	}
}

// Past maxBytes the history keeps its newest entries.
func TestTrimAndConcurrency(t *testing.T) {
	defer func(b int64, k int) { maxBytes, keep = b, k }(maxBytes, keep)
	maxBytes, keep = 64<<10, 100
	l := mustOpen(t, stateDir(t), "big")
	e := entry(0)
	e.Summary = strings.Repeat("x", maxField)
	trimmed := false
	var last int64
	for n := 0; n < 400; n++ {
		e.Time = time.Unix(int64(1700000000+n), 0)
		last = e.Time.Unix()
		if err := l.Add(e); err != nil {
			t.Fatal(err)
		}
		fi, _ := os.Stat(l.Path())
		if fi.Size() > maxBytes {
			t.Fatalf("history at %d bytes", fi.Size())
		}
		if n > 0 && fi.Size() < maxBytes/2+1024 && n > 150 {
			trimmed = true
		}
	}
	got, bad, _ := l.List(0)
	if !trimmed || bad != 0 || len(got) > keep || len(got) < 10 || got[0].Time.Unix() != last {
		t.Fatalf("trimmed %v, %d entries, %d bad", trimmed, len(got), bad)
	}
	// Small entries: the count limit holds.
	l2 := mustOpen(t, stateDir(t), "many")
	for n := 0; n < 1200; n++ {
		l2.Add(entry(n))
	}
	if got, _, _ := l2.List(0); len(got) >= 1200 {
		t.Fatalf("%d entries: never trimmed", len(got))
	}
	if fi, _ := os.Stat(l2.Path()); fi.Size() > maxBytes {
		t.Fatalf("history at %d bytes", fi.Size())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(l.Path()), ".activity-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// Writers running at once lose nothing.
func TestConcurrentAdd(t *testing.T) {
	l := mustOpen(t, stateDir(t), "c")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				if err := l.Add(entry(i*100 + j)); err != nil {
					t.Error(err)
				}
			}
		}(i)
	}
	wg.Wait()
	got, bad, _ := l.List(0)
	if bad != 0 || len(got) != 240 {
		t.Fatalf("%d entries, %d bad", len(got), bad)
	}
}

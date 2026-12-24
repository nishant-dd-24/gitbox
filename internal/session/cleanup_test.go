//go:build !windows

package session

import (
	"bytes"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/logx"
)

// PLAN 9.3: a failing step is tried again a bounded number of times; a
// hanging step is abandoned; every step runs; the report lists them all.
func TestCleanupRetriesAndReport(t *testing.T) {
	var log bytes.Buffer
	s := &steps{log: logx.New(&log, logx.LevelDebug), tries: 3, pause: time.Millisecond,
		timeout: 100 * time.Millisecond, budget: 5 * time.Second}
	var flaky, broken, hung atomic.Int32
	block := make(chan struct{})
	defer close(block)
	s.add("release lock", func() error { return nil })
	s.add("revoke", func() error { return skip("not available") })
	s.add("remove dir", func() error {
		broken.Add(1)
		return errors.New("directory busy")
	})
	s.add("kill sandbox", func() error {
		hung.Add(1)
		<-block
		return nil
	})
	s.add("close proxy", func() error {
		if flaky.Add(1) < 3 {
			return errors.New("not yet")
		}
		return nil
	})
	start := time.Now()
	rs, err := s.run()
	if !errors.Is(err, ErrCleanup) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("cleanup took %s", d)
	}
	want := []struct {
		name, state string
		tries       int
	}{
		{"close proxy", "done", 3},
		{"kill sandbox", "TIMED OUT", 1},
		{"remove dir", "FAILED", 3},
		{"revoke", "SKIPPED", 1},
		{"release lock", "done", 1},
	}
	if len(rs) != len(want) {
		t.Fatalf("%d results: %+v", len(rs), rs)
	}
	for i, w := range want {
		if rs[i].name != w.name || rs[i].state != w.state || rs[i].tries != w.tries {
			t.Errorf("step %d: got %+v, want %+v", i, rs[i], w)
		}
	}
	if hung.Load() != 1 || broken.Load() != 3 {
		t.Errorf("hung step started %d times, broken step %d times", hung.Load(), broken.Load())
	}
	tr := teardownReport(Params{GitOp: &GitOp{Name: "status"}}, rs, false)
	if tr.What != "status" || tr.Destroyed || len(tr.Steps) != len(want) || tr.Ended.IsZero() {
		t.Fatalf("teardown %+v", tr)
	}
	for i, w := range []CleanupStep{
		{Name: "close proxy", State: "done", Tries: 3},
		{Name: "kill sandbox", State: "TIMED OUT", Tries: 1, Err: "did not finish within 100ms"},
		{Name: "remove dir", State: "FAILED", Tries: 3, Err: "directory busy"},
		{Name: "revoke", State: "SKIPPED", Tries: 1, Err: "not available"},
		{Name: "release lock", State: "done", Tries: 1},
	} {
		if tr.Steps[i] != w {
			t.Errorf("teardown step %d: %+v, want %+v", i, tr.Steps[i], w)
		}
	}
	if tr := teardownReport(Params{Upload: &Upload{}}, nil, true); tr.What != "recovery upload" || !tr.Destroyed {
		t.Errorf("upload teardown %+v", tr)
	}
	rep := cleanupReport(rs)
	for _, line := range []string{
		"session NOT fully destroyed",
		"done      close proxy (3 tries)",
		"TIMED OUT kill sandbox: did not finish within 100ms",
		"FAILED    remove dir (3 tries): directory busy",
		"SKIPPED   revoke\n",
		"gitbox --cleanup",
	} {
		if !strings.Contains(rep, line) {
			t.Errorf("report lacks %q:\n%s", line, rep)
		}
	}
}

// The overall budget stops retries, not steps: every step still runs once.
func TestCleanupBudget(t *testing.T) {
	s := &steps{log: logx.New(&bytes.Buffer{}, logx.LevelError), tries: 100, pause: 20 * time.Millisecond,
		timeout: time.Second, budget: 50 * time.Millisecond}
	ran := 0
	s.add("last", func() error { ran++; return nil })
	s.add("always fails", func() error { return errors.New("no") })
	rs, err := s.run()
	if err == nil || ran != 1 || rs[0].tries > 4 {
		t.Fatalf("err %v ran %d results %+v", err, ran, rs)
	}
}

// A step added with its own bound may run longer than the default; the
// default still applies to the others.
func TestCleanupStepOwnTimeout(t *testing.T) {
	s := &steps{log: logx.New(&bytes.Buffer{}, logx.LevelError), timeout: 30 * time.Millisecond}
	s.add("slow, default bound", func() error { time.Sleep(200 * time.Millisecond); return nil })
	s.addWithin("slow, own bound", time.Second, func() error { time.Sleep(100 * time.Millisecond); return nil })
	rs, err := s.run()
	if err == nil || rs[0].state != "done" || rs[1].state != "TIMED OUT" {
		t.Fatalf("err %v results %+v", err, rs)
	}
}

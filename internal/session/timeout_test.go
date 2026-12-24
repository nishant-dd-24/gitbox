//go:build !windows

package session

import (
	"strings"
	"testing"
	"time"
)

func waitEnd(t *testing.T, ch chan *Terminated, d time.Duration) *Terminated {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(d):
		return nil
	}
}

func TestTotalTimeLimit(t *testing.T) {
	ch := make(chan *Terminated, 1)
	stop := watchTimeouts(50*time.Millisecond, 0, nil, func(x *Terminated) { ch <- x })
	defer stop()
	x := waitEnd(t, ch, 2*time.Second)
	if x == nil || x.Code != ExitTimeout || !strings.Contains(x.Reason, "time limit") {
		t.Fatalf("%+v", x)
	}
}

func TestIdleLimitResetByActivity(t *testing.T) {
	ch := make(chan *Terminated, 1)
	act := &activity{}
	// The limit is far above any pause of a busy computer, so activity
	// every 50 ms always comes in time (F-03).
	const limit = 1500 * time.Millisecond
	stop := watchTimeouts(0, limit, act, func(x *Terminated) { ch <- x })
	defer stop()
	for start := time.Now(); time.Since(start) < limit+500*time.Millisecond; {
		time.Sleep(50 * time.Millisecond)
		act.touch()
	}
	if x := waitEnd(t, ch, 0); x != nil {
		t.Fatalf("ended despite activity: %+v", x)
	}
	x := waitEnd(t, ch, 10*time.Second)
	if x == nil || !strings.Contains(x.Reason, "no terminal activity") {
		t.Fatalf("%+v", x)
	}
}

func TestIdleLimitNeedsTerminal(t *testing.T) {
	ch := make(chan *Terminated, 1)
	stop := watchTimeouts(0, 20*time.Millisecond, nil, func(x *Terminated) { ch <- x })
	defer stop()
	if x := waitEnd(t, ch, 200*time.Millisecond); x != nil {
		t.Fatalf("idle limit applied without a terminal: %+v", x)
	}
}

func TestStopEndsWatch(t *testing.T) {
	ch := make(chan *Terminated, 1)
	stop := watchTimeouts(50*time.Millisecond, 0, nil, func(x *Terminated) { ch <- x })
	stop()
	if x := waitEnd(t, ch, 200*time.Millisecond); x != nil {
		t.Fatalf("ended after stop: %+v", x)
	}
}

func TestHuman(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Minute: "1 minute", 90 * time.Minute: "90 minutes", 1500 * time.Millisecond: "1.5s"} {
		if got := human(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

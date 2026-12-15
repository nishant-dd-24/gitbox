package ratelimit

import (
	"testing"
	"time"
)

func TestBucket(t *testing.T) {
	now := time.Unix(1000, 0)
	b := New(2, 3)
	b.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !b.Allow() {
			t.Fatalf("burst: event %d refused", i)
		}
	}
	if b.Allow() {
		t.Fatal("event past the burst allowed")
	}
	now = now.Add(500 * time.Millisecond) // one token at 2/s
	if !b.Allow() || b.Allow() {
		t.Fatal("refill after 0.5 s should allow exactly one")
	}
	now = now.Add(time.Hour) // never more than the burst
	n := 0
	for b.Allow() {
		n++
	}
	if n != 3 {
		t.Fatalf("after a long pause %d allowed, want 3", n)
	}
	now = now.Add(-time.Hour) // a clock going back adds nothing
	if b.Allow() {
		t.Fatal("clock going back refilled the bucket")
	}
}

func TestNewRejectsNonsense(t *testing.T) {
	for _, c := range []struct {
		rate  float64
		burst int
	}{{0, 1}, {1, 0}, {-1, 5}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%v, %d) did not panic", c.rate, c.burst)
				}
			}()
			New(c.rate, c.burst)
		}()
	}
}

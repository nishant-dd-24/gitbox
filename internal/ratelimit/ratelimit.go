// Package ratelimit is a token bucket for the host-side services that
// code in the sandbox can call (PLAN 7.3).
package ratelimit

import (
	"sync"
	"time"
)

// Bucket allows Burst events at once and Rate events per second after
// that. The zero value allows nothing; use New.
type Bucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// New returns a full bucket. rate must be above 0 and burst at least 1.
func New(rate float64, burst int) *Bucket {
	if rate <= 0 || burst < 1 {
		panic("ratelimit: rate must be above 0 and burst at least 1")
	}
	return &Bucket{rate: rate, burst: float64(burst), tokens: float64(burst), now: time.Now}
}

// Allow takes one token if there is one.
func (b *Bucket) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if !b.last.IsZero() {
		if d := now.Sub(b.last).Seconds(); d > 0 {
			b.tokens = min(b.burst, b.tokens+d*b.rate)
		}
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

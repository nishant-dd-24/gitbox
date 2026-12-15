// Package auth implements GitHub device authorization and holds the
// resulting token in supervisor memory only (SRS §6.5, DESIGN §10).
package auth

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
)

// ErrWiped is returned when a wiped secret is used.
var ErrWiped = errors.New("credential has been wiped")

// maxSecret bounds a secret's length; GitHub tokens are at most 255 bytes.
const maxSecret = 1024

// Secret holds a credential in its own anonymous memory mapping, outside
// the Go heap: locked against swapping where the kernel allows it,
// excluded from core dumps, zeroed and unmapped by Wipe. It never formats
// as its value. Transient copies made while sending a request (header
// strings inside net/http) are outside its control; DESIGN §10 lists them
// as a residual risk.
type Secret struct {
	mu     sync.Mutex
	mem    []byte // whole mapping
	n      int    // used length
	locked bool   // mlock succeeded
}

// NewSecret copies b into a fresh mapping. The caller should zero b.
func NewSecret(b []byte) (*Secret, error) {
	if len(b) == 0 || len(b) > maxSecret {
		return nil, fmt.Errorf("credential length %d out of range", len(b))
	}
	page := syscall.Getpagesize()
	mem, err := syscall.Mmap(-1, 0, page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		return nil, fmt.Errorf("credential memory: %w", err)
	}
	s := &Secret{mem: mem, n: len(b)}
	// MADV_DONTDUMP keeps it out of core dumps even if dumping is enabled.
	_ = syscall.Madvise(mem, 16 /* MADV_DONTDUMP */)
	s.locked = syscall.Mlock(mem) == nil
	copy(mem, b)
	return s, nil
}

// Use calls fn with the secret's bytes. fn must not retain the slice.
func (s *Secret) Use(fn func([]byte) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mem == nil {
		return ErrWiped
	}
	return fn(s.mem[:s.n])
}

// Wipe zeroes and unmaps the secret. It is safe to call more than once.
func (s *Secret) Wipe() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mem == nil {
		return nil
	}
	for i := range s.mem {
		s.mem[i] = 0
	}
	for _, c := range s.mem {
		if c != 0 {
			return errors.New("credential memory was not zeroed")
		}
	}
	if s.locked {
		_ = syscall.Munlock(s.mem)
	}
	err := syscall.Munmap(s.mem)
	s.mem, s.n = nil, 0
	return err
}

// Locked reports whether the secret is locked in memory (not swappable).
func (s *Secret) Locked() bool { return s.locked }

// Wiped reports whether Wipe has run.
func (s *Secret) Wiped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mem == nil
}

// String and GoString never reveal the value.
func (s *Secret) String() string   { return "[credential]" }
func (s *Secret) GoString() string { return "[credential]" }

// MarshalText refuses, so a secret cannot be serialised by accident.
func (s *Secret) MarshalText() ([]byte, error) {
	return nil, errors.New("credentials are not serialisable")
}

// zero clears a buffer that held credential bytes.
func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

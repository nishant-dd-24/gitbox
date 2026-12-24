//go:build !windows

package session

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// State is a session lifecycle state (SRS §8.1).
type State int

// Session states. Failed is entered only when cleanup itself fails, so the
// user is never told a session was destroyed without verification.
const (
	Initializing State = iota
	Preflight
	Authenticating
	Preparing
	Verifying
	Running
	Terminating
	Cleaning
	Destroyed
	Failed
)

var stateNames = [...]string{"INITIALIZING", "PREFLIGHT", "AUTHENTICATING", "PREPARING", "VERIFYING", "RUNNING", "TERMINATING", "CLEANING", "DESTROYED", "FAILED"}

func (s State) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return fmt.Sprintf("State(%d)", int(s))
}

// allowed reports whether from -> to is a valid transition: forward along
// the main line one step at a time; from any state before Terminating
// straight to Terminating (failure or termination trigger); Cleaning ends
// in Destroyed or Failed.
func allowed(from, to State) bool {
	switch {
	case from < Terminating && to == Terminating:
		return true
	case from < Cleaning && to == from+1:
		return true
	case from == Cleaning && (to == Destroyed || to == Failed):
		return true
	}
	return false
}

// Transition is one recorded state change.
type Transition struct {
	From, To State
	At       time.Time
	Reason   string
}

// Machine tracks a session's state. It is safe for concurrent use.
type Machine struct {
	mu      sync.Mutex
	state   State
	history []Transition
	notify  func(Transition)
}

// NewMachine starts in Initializing; notify (may be nil) sees every change.
func NewMachine(notify func(Transition)) *Machine {
	return &Machine{state: Initializing, notify: notify}
}

// State returns the current state.
func (m *Machine) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// To moves to a new state. Invalid transitions are programming errors and
// are returned as errors without changing state.
func (m *Machine) To(to State, reason string) error {
	m.mu.Lock()
	from := m.state
	if !allowed(from, to) {
		m.mu.Unlock()
		return fmt.Errorf("invalid session transition %s -> %s", from, to)
	}
	t := Transition{From: from, To: to, At: time.Now(), Reason: reason}
	m.state = to
	m.history = append(m.history, t)
	m.mu.Unlock()
	if m.notify != nil {
		m.notify(t)
	}
	return nil
}

// Terminate moves to Terminating unless the session is already
// terminating or later; it reports whether it made the change.
func (m *Machine) Terminate(reason string) bool {
	return m.To(Terminating, reason) == nil
}

// History returns the transitions so far.
func (m *Machine) History() []Transition {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Transition(nil), m.history...)
}

// Path renders the visited states, e.g. "INITIALIZING>PREFLIGHT>...".
func (m *Machine) Path() string {
	h := m.History()
	parts := []string{Initializing.String()}
	for _, t := range h {
		parts = append(parts, t.To.String())
	}
	return strings.Join(parts, ">")
}

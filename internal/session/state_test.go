//go:build !windows

package session

import "testing"

func TestHappyPath(t *testing.T) {
	var seen []Transition
	m := NewMachine(func(tr Transition) { seen = append(seen, tr) })
	for s := Preflight; s <= Destroyed; s++ {
		if err := m.To(s, ""); err != nil {
			t.Fatal(err)
		}
	}
	if m.State() != Destroyed || len(seen) != 8 {
		t.Fatalf("%s %d", m.State(), len(seen))
	}
	if m.Path() != "INITIALIZING>PREFLIGHT>AUTHENTICATING>PREPARING>VERIFYING>RUNNING>TERMINATING>CLEANING>DESTROYED" {
		t.Fatal(m.Path())
	}
}

func TestFailureBeforeRunningGoesToCleanup(t *testing.T) {
	for s := Initializing; s < Terminating; s++ {
		m := &Machine{state: s}
		if !m.Terminate("boom") || m.State() != Terminating {
			t.Fatalf("from %s", s)
		}
		if m.Terminate("again") {
			t.Fatal("terminated twice")
		}
	}
}

func TestInvalidTransitions(t *testing.T) {
	bad := [][2]State{
		{Initializing, Running},  // skipping preflight and verification
		{Preparing, Running},     // skipping verification
		{Verifying, Cleaning},    // skipping termination
		{Running, Destroyed},     // claiming destruction without cleanup
		{Terminating, Destroyed}, // same
		{Destroyed, Running},     // resurrection
		{Failed, Destroyed},      // a failed cleanup is never re-labelled
		{Cleaning, Running},
	}
	for _, b := range bad {
		m := &Machine{state: b[0]}
		if err := m.To(b[1], ""); err == nil {
			t.Errorf("%s -> %s allowed", b[0], b[1])
		}
		if m.State() != b[0] {
			t.Errorf("state changed on invalid transition")
		}
	}
	if (&Machine{state: Cleaning}).To(Failed, "x") != nil {
		t.Fatal("Cleaning -> Failed refused")
	}
}

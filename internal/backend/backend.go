//go:build !windows

// Package backend defines the sandbox backend interface, the registry of
// backends and fail-closed backend selection (SRS §5.1, §5.5).
package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/profile"
)

// Finding is one observation made while probing a backend.
type Finding struct {
	Capability profile.Capability // empty for general notes
	OK         bool
	Detail     string
}

// Capabilities is what a backend can actually enforce on this host,
// established by probing, never by assumption.
type Capabilities struct {
	Set      profile.Set
	Findings []Finding
}

// Backend is implemented by every sandbox technology. The interface grows
// as phases land (SRS §5.1 notes the API may evolve).
type Backend interface {
	// Name is the stable identifier used on the command line.
	Name() string
	// Detect reports whether the backend is installed and usable at all.
	Detect(ctx context.Context) error
	// Capabilities probes what the backend enforces on this host.
	Capabilities(ctx context.Context) (Capabilities, error)
}

// AutoOrder is the order tried by --backend auto (SRS §5.5).
var AutoOrder = []string{"bwrap", "podman", "docker"}

// Registry maps names to backends.
type Registry map[string]Backend

// Rejection explains why a backend was not chosen.
type Rejection struct {
	Backend string
	Reason  string
}

// SelectionError is returned when no acceptable backend exists.
type SelectionError struct {
	Requested  string
	Rejections []Rejection
}

func (e *SelectionError) Error() string {
	var b strings.Builder
	if e.Requested == "auto" {
		b.WriteString("no backend satisfies the security profile")
	} else {
		fmt.Fprintf(&b, "backend %s cannot be used", e.Requested)
	}
	for _, r := range e.Rejections {
		fmt.Fprintf(&b, "\n  %s: %s", r.Backend, r.Reason)
	}
	return b.String()
}

// ErrUnknownBackend is returned for names not in the registry.
var ErrUnknownBackend = errors.New("unknown backend")

// Selected is the outcome of a successful selection.
type Selected struct {
	Backend      Backend
	Capabilities Capabilities
	Verdict      profile.Verdict
	// Skipped lists, for "auto", each backend tried before the chosen one
	// and why it was not used (PLAN 8.1).
	Skipped []Rejection
}

// Explain describes how the backend was chosen, one line per backend
// that "auto" skipped; it is empty when nothing was skipped.
func (s *Selected) Explain() string {
	if len(s.Skipped) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "auto chose %s; not used:", s.Backend.Name())
	for _, r := range s.Skipped {
		fmt.Fprintf(&b, "\n  %s: %s", r.Backend, strings.ReplaceAll(r.Reason, "\n", "\n    "))
	}
	return b.String()
}

// Select picks a backend for the request and profile. An explicit name is
// used or refused, never substituted. "auto" picks the first backend in
// AutoOrder whose probed capabilities satisfy every requirement.
func Select(ctx context.Context, reg Registry, requested string, prof profile.Profile) (*Selected, error) {
	try := func(name string) (*Selected, *Rejection) {
		b, ok := reg[name]
		if !ok {
			return nil, &Rejection{name, "not available in this build"}
		}
		if err := b.Detect(ctx); err != nil {
			return nil, &Rejection{name, err.Error()}
		}
		caps, err := b.Capabilities(ctx)
		if err != nil {
			return nil, &Rejection{name, "capability probe failed: " + err.Error()}
		}
		v := prof.Evaluate(caps.Set)
		if !v.OK() {
			return nil, &Rejection{name, v.String()}
		}
		return &Selected{Backend: b, Capabilities: caps, Verdict: v}, nil
	}

	if requested != "auto" {
		if _, ok := reg[requested]; !ok {
			known := false
			for _, n := range AutoOrder {
				known = known || n == requested
			}
			if !known {
				return nil, fmt.Errorf("%w %q", ErrUnknownBackend, requested)
			}
		}
		s, rej := try(requested)
		if rej != nil {
			return nil, &SelectionError{Requested: requested, Rejections: []Rejection{*rej}}
		}
		return s, nil
	}
	serr := &SelectionError{Requested: "auto"}
	for _, name := range AutoOrder {
		s, rej := try(name)
		if rej == nil {
			s.Skipped = serr.Rejections
			return s, nil
		}
		serr.Rejections = append(serr.Rejections, *rej)
	}
	return nil, serr
}

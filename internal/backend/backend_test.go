//go:build !windows

package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

type fakeBackend struct {
	name      string
	detectErr error
	caps      profile.Set
}

func (f *fakeBackend) Name() string                 { return f.name }
func (f *fakeBackend) Detect(context.Context) error { return f.detectErr }
func (f *fakeBackend) Capabilities(context.Context) (Capabilities, error) {
	return Capabilities{Set: f.caps}, nil
}

func full() profile.Set {
	p, _ := profile.Get(profile.Strict)
	s := profile.Set{}
	for c := range p.Required {
		s[c] = true
	}
	return s
}

func without(s profile.Set, c profile.Capability) profile.Set {
	out := profile.Set{}
	for k, v := range s {
		out[k] = v
	}
	delete(out, c)
	return out
}

func strict() profile.Profile { p, _ := profile.Get(profile.Strict); return p }

func TestExplicitBackendNeverSubstituted(t *testing.T) {
	reg := Registry{
		"bwrap":  &fakeBackend{name: "bwrap", caps: full()},
		"docker": &fakeBackend{name: "docker", caps: without(full(), profile.MemoryLimit)},
	}
	_, err := Select(context.Background(), reg, "docker", strict())
	var se *SelectionError
	if !errors.As(err, &se) || se.Requested != "docker" || len(se.Rejections) != 1 {
		t.Fatalf("explicit docker must fail, not fall back: %v", err)
	}
	if !strings.Contains(err.Error(), "cgroup-memory") {
		t.Fatalf("error must name the missing capability: %v", err)
	}
}

func TestExplicitBackendNotInstalled(t *testing.T) {
	reg := Registry{
		"bwrap":  &fakeBackend{name: "bwrap", caps: full()},
		"podman": &fakeBackend{name: "podman", detectErr: errors.New("podman not found"), caps: full()},
	}
	if _, err := Select(context.Background(), reg, "podman", strict()); err == nil {
		t.Fatal("missing podman must not fall back to bwrap")
	}
}

func TestAutoOrderAndRejections(t *testing.T) {
	reg := Registry{
		"bwrap":  &fakeBackend{name: "bwrap", detectErr: errors.New("bwrap not found")},
		"podman": &fakeBackend{name: "podman", caps: without(full(), profile.Egress)},
		"docker": &fakeBackend{name: "docker", caps: full()},
	}
	s, err := Select(context.Background(), reg, "auto", strict())
	if err != nil || s.Backend.Name() != "docker" {
		t.Fatalf("auto should pick docker, got %v %v", s, err)
	}
	// PLAN 8.1: the choice says why each earlier backend was not used.
	e := s.Explain()
	for _, want := range []string{"auto chose docker; not used:", "\n  bwrap: bwrap not found", "\n  podman: ", "egress"} {
		if !strings.Contains(e, want) {
			t.Errorf("Explain() = %q, missing %q", e, want)
		}
	}
	reg["docker"] = &fakeBackend{name: "docker", caps: without(full(), profile.NetNS)}
	_, err = Select(context.Background(), reg, "auto", strict())
	var se *SelectionError
	if !errors.As(err, &se) || len(se.Rejections) != 3 {
		t.Fatalf("auto must report every rejection: %v", err)
	}
}

func TestAutoPrefersBwrap(t *testing.T) {
	reg := Registry{
		"bwrap":  &fakeBackend{name: "bwrap", caps: full()},
		"podman": &fakeBackend{name: "podman", caps: full()},
	}
	s, err := Select(context.Background(), reg, "auto", strict())
	if err != nil || s.Backend.Name() != "bwrap" {
		t.Fatalf("got %v %v", s, err)
	}
	if e := s.Explain(); e != "" {
		t.Errorf("nothing was skipped, but Explain() = %q", e)
	}
}

func TestUnknownBackend(t *testing.T) {
	if _, err := Select(context.Background(), Registry{}, "lxc", strict()); !errors.Is(err, ErrUnknownBackend) {
		t.Fatalf("got %v", err)
	}
}

func TestStandardProfileAcceptsMissingLimits(t *testing.T) {
	std, _ := profile.Get(profile.Standard)
	reg := Registry{"bwrap": &fakeBackend{name: "bwrap", caps: without(full(), profile.MemoryLimit)}}
	s, err := Select(context.Background(), reg, "bwrap", std)
	if err != nil || len(s.Verdict.Unenforced) == 0 {
		t.Fatalf("standard should start and report unenforced limits: %v %v", s, err)
	}
}

func TestDescribeFailuresFirst(t *testing.T) {
	got := Describe(verify.Findings{{Check: "a", OK: true, Detail: "fine"}, {Check: "b", Detail: "bad"}})
	if got != "  FAIL b: bad\n  ok   a: fine\n" {
		t.Fatalf("got %q", got)
	}
}

package profile

import (
	"strings"
	"testing"
)

func all() Set {
	return NewSet(append(append([]Capability{}, base...), resource...)...)
}

func TestStrictNeedsEverything(t *testing.T) {
	p, _ := Get(Strict)
	if v := p.Evaluate(all()); !v.OK() || len(v.Unenforced) != 0 {
		t.Fatalf("full capability set should satisfy strict: %v", v)
	}
	for _, c := range all().Sorted() {
		have := all()
		delete(have, c)
		if v := p.Evaluate(have); v.OK() {
			t.Errorf("strict satisfied without %s", c)
		}
	}
}

func TestStandardRelaxesOnlyResourceLimits(t *testing.T) {
	p, _ := Get(Standard)
	have := NewSet(base...)
	v := p.Evaluate(have)
	if !v.OK() {
		t.Fatalf("standard should start without cgroups: %v", v)
	}
	if len(v.Unenforced) != len(resource) {
		t.Fatalf("every missing limit must be reported, got %v", v.Unenforced)
	}
	if !strings.Contains(v.String(), "NOT ENFORCED") {
		t.Fatalf("verdict must announce unenforced limits: %s", v)
	}
	for _, c := range base {
		h := NewSet(base...)
		delete(h, c)
		if p.Evaluate(h).OK() {
			t.Errorf("standard satisfied without isolation capability %s", c)
		}
	}
}

func TestUnknownProfile(t *testing.T) {
	if _, err := Get("loose"); err == nil {
		t.Fatal("unknown profile accepted")
	}
}

func TestVerdictStringMissing(t *testing.T) {
	p, _ := Get(Strict)
	v := p.Evaluate(Set{})
	if v.OK() || !strings.Contains(v.String(), "NOT SATISFIED") {
		t.Fatalf("unexpected %s", v)
	}
}

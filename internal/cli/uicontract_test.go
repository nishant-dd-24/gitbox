//go:build !windows

package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

type namedBackend string

func (n namedBackend) Name() string               { return string(n) }
func (namedBackend) Detect(context.Context) error { return errors.New("not used") }
func (namedBackend) Capabilities(context.Context) (backend.Capabilities, error) {
	return backend.Capabilities{}, errors.New("not used")
}

func TestUIContract(t *testing.T) {
	cfg := &config.Config{Profile: string(profile.Standard), Limits: config.Limits{MemoryMiB: 512, TimeoutMinutes: 10}}
	sel := &backend.Selected{Backend: namedBackend("podman"),
		Verdict: profile.Verdict{Profile: profile.Standard, Unenforced: []profile.Capability{profile.MemoryLimit}}}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	c := uiContract(sel, cfg, now)
	if c == nil || c.Backend != "podman" || c.Profile != "standard" || !c.Checked.Equal(now) {
		t.Fatalf("contract %+v", c)
	}
	prof, _ := profile.Get(profile.Standard)
	if len(c.Rows) != len(prof.Required)+len(prof.BestEffort) {
		t.Fatalf("%d rows for %d protections", len(c.Rows), len(prof.Required)+len(prof.BestEffort))
	}
	var off []string
	for _, r := range c.Rows {
		if !r.Enforced {
			off = append(off, r.What)
		}
		if strings.HasPrefix(r.What, "cgroup-") || r.What == "" {
			t.Errorf("row without words: %q", r.What)
		}
	}
	if len(off) != 1 || off[0] != "memory limit (cgroup-memory)" {
		t.Errorf("not enforced: %q", off)
	}
	all := strings.Join(c.Limits, "\n")
	for _, w := range []string{"Memory: 512 MiB.", "stopped after 10 minutes.", "only where its protection above is enforced"} {
		if !strings.Contains(all, w) {
			t.Errorf("limits lack %q:\n%s", w, all)
		}
	}
	if strings.Contains(all, "CPUs") {
		t.Errorf("an unset limit is shown:\n%s", all)
	}
	if uiContract(nil, cfg, now) != nil {
		t.Error("a contract without a chosen backend")
	}
	if len(limitWords(config.Limits{})) != 0 {
		t.Error("no limits, yet limit lines")
	}
	// Every capability a profile can name has words.
	for _, n := range []profile.Name{profile.Strict, profile.Standard} {
		p, _ := profile.Get(n)
		for _, set := range []profile.Set{p.Required, p.BestEffort} {
			for _, cp := range set.Sorted() {
				if _, ok := capWords[cp]; !ok {
					t.Errorf("%s has no words", cp)
				}
			}
		}
	}
}

func TestUITeardown(t *testing.T) {
	r := session.TeardownReport{What: "fetch", Ended: time.Unix(5, 0), Destroyed: false,
		Steps: []session.CleanupStep{{Name: "terminate sandbox", State: "FAILED", Tries: 3, Err: "busy"}}}
	got := uiTeardown(r)
	if got.What != "fetch" || got.Destroyed || len(got.Steps) != 1 || got.Steps[0].State != "FAILED" ||
		got.Steps[0].Tries != 3 || got.Steps[0].Err != "busy" || !got.Ended.Equal(r.Ended) {
		t.Errorf("%+v", got)
	}
}

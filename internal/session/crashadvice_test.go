//go:build !windows

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
)

func TestCrashAdvice(t *testing.T) {
	now := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	stale := func(c *runtimedir.Credential) runtimedir.Stale {
		return runtimedir.Stale{ID: "abc", Reason: "supervisor not running", Meta: &runtimedir.Meta{Credential: c}}
	}
	if a := CrashAdvice(runtimedir.Stale{ID: "abc"}, now); a != "" {
		t.Fatalf("no metadata: %q", a)
	}
	if a := CrashAdvice(stale(nil), now); a != "" {
		t.Fatalf("no credential: %q", a)
	}
	for _, c := range []struct {
		cred      runtimedir.Credential
		want, not []string
	}{
		{runtimedir.Credential{Kind: string(auth.KindApp), Expires: now.Add(7 * time.Hour)},
			[]string{"GitHub App sign-in", "nothing withdrew it from GitHub", "in 7 hours", "github.com/settings/apps/authorizations"},
			[]string{"expired", "no expiry"}},
		{runtimedir.Credential{Kind: string(auth.KindApp), Expires: now.Add(-time.Minute)},
			[]string{"expired", "no longer accepts it"}, []string{"settings"}},
		{runtimedir.Credential{Kind: string(auth.KindApp)},
			[]string{"reported no expiry", "until you remove it", "github.com/settings/apps/authorizations"}, []string{"expired"}},
		{runtimedir.Credential{Kind: string(auth.KindOAuth)},
			[]string{"OAuth app sign-in", "reported no expiry", "github.com/settings/applications"}, []string{"expired"}},
	} {
		a := CrashAdvice(stale(&c.cred), now)
		for _, w := range c.want {
			if !strings.Contains(a, w) {
				t.Errorf("%+v: %q lacks %q", c.cred, a, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(a, w) {
				t.Errorf("%+v: %q has %q", c.cred, a, w)
			}
		}
		// Local destruction is never presented as revocation.
		if strings.Contains(a, "revoked") || strings.Contains(a, "withdrawn.") {
			t.Errorf("%q claims the credential was withdrawn", a)
		}
	}
}

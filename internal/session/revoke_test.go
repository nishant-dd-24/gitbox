//go:build !windows

package session

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
)

// The end-of-session line never calls a credential revoked unless GitHub
// refused it afterwards (D-081 (4)), and says how long one that was not
// confirmed keeps working (TR-AUTH-008).
func TestRevocationReport(t *testing.T) {
	exp := time.Date(2026, 12, 16, 12, 30, 0, 0, time.Local)
	app := &auth.Token{Kind: auth.KindApp, Expires: exp}
	oauth := &auth.Token{Kind: auth.KindOAuth}
	for _, c := range []struct {
		r         auth.Revocation
		err       error
		tok       *auth.Token
		done      bool
		want, not []string
	}{
		{auth.RevokeConfirmed, nil, app, true,
			[]string{"remote revocation of the GitHub credential: confirmed", "no longer accepts it", "emails you", "on your other computers need a new one"},
			[]string{"stops working", "not done", "settings"}},
		{auth.RevokeRequested, errors.New("GitHub accepted it, and the credential still worked when last checked"), app, false,
			[]string{"requested (GitHub accepted it;", "not confirmed yet", "If GitHub does not carry it out, this GitHub App credential stops working at 12:30", "github.com/settings/apps/authorizations"},
			[]string{"confirmed;", "no longer accepts"}},
		{auth.RevokeNotDone, errors.New("GitHub refused the request (HTTP 422)"), app, false,
			[]string{"not done (GitHub refused the request (HTTP 422))", "this GitHub App credential stops working at 12:30"},
			[]string{"requested", "confirmed"}},
		{auth.RevokeNotDone, errors.New("cannot reach GitHub's API"), oauth, false,
			[]string{"not done", "this OAuth App credential does not expire; withdraw it at https://github.com/settings/applications"},
			[]string{"stops working", "confirmed"}},
	} {
		line, reason := revocationReport(c.r, c.err, c.tok)
		if (reason == "") != c.done {
			t.Errorf("%v: reason %q", c.r, reason)
		}
		for _, w := range c.want {
			if !strings.Contains(line, w) {
				t.Errorf("%q lacks %q", line, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(line, w) {
				t.Errorf("%q has %q", line, w)
			}
		}
		if strings.Contains(line, "revoked") {
			t.Errorf("%q says revoked", line)
		}
	}
}

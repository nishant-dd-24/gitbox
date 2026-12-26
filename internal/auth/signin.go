package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Grant is what a sign-in gave, as GitHub reports it. It holds nothing
// secret.
type Grant struct {
	Kind    Kind
	Scopes  []string
	Expires time.Time // zero when it does not expire
	// Unbound is why the credential was not asked for one repository only.
	Unbound string
	// Reach is what a GitHub App credential reaches; without it
	// ReachProblem says why that is not known.
	Reach        *Reach
	ReachProblem string
	Who          Account
	WhoProblem   string
}

// Account is the GitHub account that signed in.
type Account struct {
	ID    int64
	Login string
	Name  string // as the user wrote it, on one line; may be empty
}

// Address is the account's address that GitHub gives out so that commits
// need not show a real one.
func (a Account) Address() string {
	if a.ID <= 0 || a.Login == "" {
		return ""
	}
	return fmt.Sprintf("%d+%s@users.noreply.github.com", a.ID, a.Login)
}

// SignIn runs the device flow for owner/repo. The token request names the
// repository's number when GitHub shows it before sign-in, so a GitHub App
// credential reaches that repository only; afterwards GitHub is asked what
// the credential really reaches (D-040). shown gets the code as soon as
// there is one, and nil when it is no longer needed.
//
// With owner "" no repository is chosen yet: the credential is not limited,
// and what it reaches is not asked.
func (f *Flow) SignIn(ctx context.Context, owner, repo string, shown func(*Code)) (*Token, *Grant, error) {
	id, g := owner+"/"+repo, &Grant{}
	if owner == "" {
		g.Unbound = "the sign-in came before the project was chosen"
	} else if f.RepositoryID == 0 {
		rid, err := f.LookupRepository(ctx, owner, repo)
		switch {
		case err == nil:
			f.RepositoryID = rid
			f.Log.Infof("GitHub repository %s has number %d; the credential will be asked for that repository only", id, rid)
		case errors.Is(err, ErrNotVisible), errors.Is(err, ErrRateLimited):
			g.Unbound = err.Error()
			f.Log.Infof("credential not limited to %s: %v", id, err)
		default:
			return nil, nil, fmt.Errorf("looking up %s: %w", id, err)
		}
	}
	code, err := f.Start(ctx)
	if err != nil {
		return nil, nil, err
	}
	shown(code)
	defer shown(nil)
	tok, err := f.Wait(ctx, code)
	if err != nil {
		return nil, nil, err
	}
	if !tok.Secret.Locked() {
		f.Log.Infof("the GitHub credential could not be locked in memory (RLIMIT_MEMLOCK); it is still excluded from core dumps")
	}
	g.Kind, g.Scopes, g.Expires = tok.Kind, tok.Scopes, tok.Expires
	switch {
	case g.Kind == KindOAuth:
		f.Log.Infof("credential: OAuth app, scopes %v", g.Scopes)
	case g.Kind != KindApp:
		f.Log.Infof("credential: unrecognised kind")
	case owner == "":
		f.Log.Infof("credential: GitHub App, for a project that is not chosen yet")
	default:
		f.AskReach(ctx, tok, g, id)
	}
	return tok, g, nil
}

// AskReach notes in g what a GitHub App credential reaches, and whether id
// is among it.
func (f *Flow) AskReach(ctx context.Context, tok *Token, g *Grant, id string) {
	r, err := f.Reach(ctx, tok, id, f.RepositoryID, 0)
	if err != nil {
		g.Reach, g.ReachProblem = nil, err.Error()
		f.Log.Infof("credential: GitHub App, reach not confirmed: %v", err)
		return
	}
	r.Names, r.Empty = nil, nil // one is enough
	g.Reach, g.ReachProblem = r, ""
	f.Log.Infof("credential: GitHub App, reaches %d repositories, includes %s: %v, only it: %v", r.Repositories, id, r.Includes, r.Only)
}

var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9_-]{0,98}[A-Za-z0-9])?$`)

// WhoAmI asks GitHub whose credential tok is.
func (f *Flow) WhoAmI(ctx context.Context, tok *Token, g *Grant) error {
	var u struct {
		ID    int64           `json:"id"`
		Login string          `json:"login"`
		Name  json.RawMessage `json:"name"` // may be null
	}
	if err := f.getJSON(ctx, "/user", tok.Secret, &u); err != nil {
		return err
	}
	if u.ID <= 0 || !loginRE.MatchString(u.Login) {
		return errors.New("GitHub's answer about the account is malformed")
	}
	g.Who = Account{ID: u.ID, Login: u.Login}
	var name string
	if json.Unmarshal(u.Name, &name) == nil {
		// Neither Git nor a list of commits can use these.
		name = strings.Map(func(r rune) rune {
			if strings.ContainsRune("<>\n\r\t\x00", r) {
				return ' '
			}
			return r
		}, name)
		g.Who.Name = textsafe.Line(strings.Join(strings.Fields(name), " "), 100)
	}
	return nil
}

const expiryClock = "15:04"

// Describe says what the credential reaches and until when, from what
// GitHub reports rather than from what was asked for.
func (g *Grant) Describe(id string) string {
	until := "It does not expire on its own."
	if !g.Expires.IsZero() {
		until = fmt.Sprintf("It stops working at %s (in %s).", g.Expires.Format(expiryClock), RoundHours(time.Until(g.Expires)))
	}
	switch {
	case g.Kind == KindOAuth:
		return "It comes from an OAuth app and reaches every repository your account can reach, not only " + id + ". " + until +
			" A GitHub App limits it to this repository (DECISIONS D-040)."
	case g.Kind != KindApp:
		return until
	case g.Reach == nil:
		return "Gitbox could not confirm which repositories it reaches (" + g.ReachProblem + "). " + until
	case g.Reach.Only:
		return "It reaches " + id + " only. " + until
	case !g.Reach.Includes:
		return "The app is not installed on " + id + ", so GitHub will refuse pushes and private fetches; install it on this repository or its organisation, then start again. " + until
	}
	why := "GitHub did not limit it to this repository"
	if g.Unbound != "" {
		why = g.Unbound
	}
	return fmt.Sprintf("It reaches %d repositories where the app is installed, not only %s: %s. %s", g.Reach.Repositories, id, why, until)
}

// WiderScopes says what the sign-in asks for when the configuration asks
// for anything but what Gitbox needs, which is repo. A GitHub App has its
// own permissions and GitHub ignores scopes for it.
func WiderScopes(scopes []string) string {
	var extra []string
	for _, s := range scopes {
		if s != "repo" && s != "public_repo" {
			extra = append(extra, s)
		}
	}
	if len(extra) == 0 {
		return ""
	}
	return textsafe.Line("auth.scopes in your configuration asks GitHub for more than Gitbox needs: "+strings.Join(extra, ", ")+
		". With an OAuth app, signing in grants all of it; Gitbox itself needs only repo.", textsafe.MaxText)
}

// RoundHours says about how long d is.
func RoundHours(d time.Duration) string {
	if d < 90*time.Minute {
		return fmt.Sprintf("%d minutes", int(d.Round(time.Minute)/time.Minute))
	}
	return fmt.Sprintf("%d hours", int(d.Round(time.Hour)/time.Hour))
}

// SettingsURL is the GitHub settings page where the user removes a
// credential of kind k.
func SettingsURL(k Kind) string {
	if k == KindApp {
		return "https://github.com/settings/apps/authorizations"
	}
	return "https://github.com/settings/applications"
}

// Report is the user's line for a revocation result, and the reason it is
// not done ("" when it is). It never calls the credential revoked unless
// GitHub then refused it (D-081 (4)).
func (r Revocation) Report(why string, k Kind, expires time.Time) (line, reason string) {
	const notice = "GitHub emails you each time it revokes one"
	if why == "" {
		why = "no reason given"
	}
	switch r {
	case RevokeConfirmed:
		line = "remote revocation of the GitHub credential: confirmed; GitHub no longer accepts it (" + notice + ")."
		if k == KindApp { // seen on GitHub on 24 Dec 2026; its documentation does not say so
			line += " GitHub ends all of your Gitbox sign-ins together: sessions on your other computers need a new one."
		}
		return line, ""
	case RevokeRequested:
		return "remote revocation of the GitHub credential: requested (GitHub accepted it; " + notice + "), not confirmed yet: " + why + ". " + unrevokedAdvice(k, expires, "If GitHub does not carry it out, "), "requested, not confirmed yet"
	}
	return "remote revocation of the GitHub credential: not done (" + why + "). " + unrevokedAdvice(k, expires, ""), "not done: " + why
}

// revokeAdvice says where the user can withdraw the app's access when
// GitHub has not confirmed a revocation (D-012, D-073 b).
func revokeAdvice(k Kind) string {
	if k != KindApp && k != KindOAuth {
		return ""
	}
	return "; to withdraw the app's access, use " + SettingsURL(k)
}

// unrevokedAdvice says how long a credential that GitHub did not confirm
// revoked keeps working, and where the user can withdraw it.
func unrevokedAdvice(k Kind, expires time.Time, lead string) string {
	switch {
	case k == KindOAuth && expires.IsZero():
		return lead + "this OAuth App credential does not expire; withdraw it at " + SettingsURL(k) + "."
	case !expires.IsZero():
		what := "it"
		if k == KindApp {
			what = "this GitHub App credential"
		}
		return lead + what + " stops working at " + expires.Format(expiryClock) + revokeAdvice(k) + "."
	}
	return lead + "it stops working when it expires" + revokeAdvice(k) + "."
}

package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// GitHub wiring (DESIGN §10): the broker listens on <rt>/git.sock, bound
// at /run/gitbox/git.sock; `__shim` serves it on 127.0.0.1:3129, the
// workspace's origin.
const (
	gitSocket   = "git.sock"
	gitInside   = "/run/gitbox/git.sock"
	gitPort     = "127.0.0.1:3129"
	githubURL   = "https://github.com"
	expiryClock = "15:04"
)

// gitEnv stops git from ever prompting for credentials in the sandbox.
var gitEnv = map[string]string{"GIT_TERMINAL_PROMPT": "0"}

func remoteURL(id workspace.ID) string {
	return "http://" + gitPort + "/" + id.Owner + "/" + id.Repo + ".git"
}

// signIn runs GitHub device authorization for repository id. With no
// client ID configured (D-011) the session continues without a
// credential: the broker then allows fetching public repositories only,
// and the user is told so. The token request names the repository's
// number when GitHub shows it before sign-in, so a GitHub App credential
// reaches that repository only; afterwards GitHub is asked what the
// credential really reaches, and the user is told (D-040).
func signIn(ctx context.Context, cfg *config.Config, given *auth.Flow, shown func(*auth.Code), id workspace.ID, out io.Writer, log *logx.Logger) (*auth.Token, *auth.Flow, error) {
	var flow auth.Flow
	if given != nil {
		flow = *given
	} else {
		hc, err := auth.NewHTTPClient(cfg.Network.UpstreamProxy)
		if err != nil {
			return nil, nil, err
		}
		flow = auth.Flow{ClientID: cfg.Auth.ClientID, Scopes: cfg.Auth.Scopes, Endpoints: auth.GitHub, HTTP: hc}
	}
	if flow.ClientID == "" {
		fmt.Fprintln(out, "gitbox: GitHub sign-in is not configured (auth.client_id, DECISIONS D-011); this session can fetch public repositories only.")
		return nil, nil, nil
	}
	unbound := ""
	if flow.RepositoryID == 0 {
		rid, err := flow.LookupRepository(ctx, id.Owner, id.Repo)
		switch {
		case err == nil:
			flow.RepositoryID = rid
			log.Infof("GitHub repository %s has number %d; the credential will be asked for that repository only", id, rid)
		case errors.Is(err, auth.ErrNotVisible), errors.Is(err, auth.ErrRateLimited):
			unbound = err.Error()
			log.Infof("credential not limited to %s: %v", id, err)
		default:
			return nil, nil, fmt.Errorf("GitHub sign-in: looking up %s: %w", id, err)
		}
	}
	code, err := flow.Start(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	if w := widerScopes(flow.Scopes); w != "" {
		fmt.Fprintln(out, "gitbox: "+w)
	}
	fmt.Fprint(out, code.Describe())
	if shown != nil {
		shown(code)
		defer shown(nil)
	}
	tok, err := flow.Wait(ctx, code)
	if err != nil {
		return nil, nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	if !tok.Secret.Locked() {
		log.Infof("the GitHub credential could not be locked in memory (RLIMIT_MEMLOCK); it is still excluded from core dumps")
	}
	fmt.Fprintln(out, "gitbox: signed in to GitHub. "+textsafe.Line(describeCredential(ctx, &flow, tok, id, unbound, log), textsafe.MaxText))
	return tok, &flow, nil
}

// widerScopes says what the sign-in asks for when the configuration asks
// for anything but what Gitbox needs, which is repo. A GitHub App has its
// own permissions and GitHub ignores scopes for it.
func widerScopes(scopes []string) string {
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

// describeCredential says what the credential reaches and until when,
// from what GitHub reports rather than from what was asked for.
func describeCredential(ctx context.Context, flow *auth.Flow, tok *auth.Token, id workspace.ID, unbound string, log *logx.Logger) string {
	until := "It does not expire on its own."
	if !tok.Expires.IsZero() {
		until = fmt.Sprintf("It stops working at %s (in %s).", tok.Expires.Format(expiryClock), roundHours(time.Until(tok.Expires)))
	}
	switch tok.Kind {
	case auth.KindOAuth:
		log.Infof("credential: OAuth app, scopes %v", tok.Scopes)
		return "It comes from an OAuth app and reaches every repository your account can reach, not only " + id.String() + ". " + until +
			" A GitHub App limits it to this repository (DECISIONS D-040)."
	case auth.KindApp:
	default:
		log.Infof("credential: unrecognised kind")
		return until
	}
	reach, err := flow.Reach(ctx, tok, id.Owner+"/"+id.Repo, flow.RepositoryID)
	if err != nil {
		log.Infof("credential: GitHub App, reach not confirmed: %v", err)
		return "Gitbox could not confirm which repositories it reaches (" + err.Error() + "). " + until
	}
	log.Infof("credential: GitHub App, reaches %d repositories, includes %s: %v, only it: %v", reach.Repositories, id, reach.Includes, reach.Only)
	switch {
	case reach.Only:
		return "It reaches " + id.String() + " only. " + until
	case !reach.Includes:
		return "The app is not installed on " + id.String() + ", so GitHub will refuse pushes and private fetches; install it on this repository or its organisation, then start again. " + until
	}
	why := "GitHub did not limit it to this repository"
	if unbound != "" {
		why = unbound
	}
	return fmt.Sprintf("It reaches %d repositories where the app is installed, not only %s: %s. %s", reach.Repositories, id, why, until)
}

func roundHours(d time.Duration) string {
	if d < 90*time.Minute {
		return fmt.Sprintf("%d minutes", int(d.Round(time.Minute)/time.Minute))
	}
	return fmt.Sprintf("%d hours", int(d.Round(time.Hour)/time.Hour))
}

// revokeAdvice says where the user can withdraw the app's access when
// GitHub has not confirmed a revocation (D-012, D-073 b).
func revokeAdvice(k auth.Kind) string {
	if k != auth.KindApp && k != auth.KindOAuth {
		return ""
	}
	return "; to withdraw the app's access, use " + settingsURL(k)
}

// settingsURL is the GitHub settings page where the user removes a
// credential of kind k.
func settingsURL(k auth.Kind) string {
	switch k {
	case auth.KindApp:
		return "https://github.com/settings/apps/authorizations"
	}
	return "https://github.com/settings/applications"
}

// revokeLimit bounds the whole revocation, the request and the checks
// after it, inside the cleanup step's own bound.
const revokeLimit = 15 * time.Second

// revokeToken asks GitHub to revoke tok (D-073 b) and tells the user what
// GitHub showed. It never calls the credential revoked unless GitHub then
// refused it (D-081 (4)). The request is sent once and never retried:
// GitHub emails the user each time and allows 60 an hour per address. A
// result short of confirmed is reported as SKIPPED, not as a failure:
// Gitbox still erases its own copy, which is the next step.
func revokeToken(f *auth.Flow, tok *auth.Token, out io.Writer, log *logx.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), revokeLimit)
	defer cancel()
	r, err := f.Revoke(ctx, tok)
	line, reason := revocationReport(r, err, tok)
	fmt.Fprintln(out, "gitbox: "+textsafe.Line(line, textsafe.MaxText))
	if reason != "" {
		log.Infof("remote revocation: %s", reason)
		return skip(reason)
	}
	return nil
}

// revocationReport is the user's line for a revocation result, and the
// reason the cleanup step is not done ("" when it is).
func revocationReport(r auth.Revocation, err error, tok *auth.Token) (line, reason string) {
	const notice = "GitHub emails you each time it revokes one"
	why := "no reason given"
	if err != nil {
		why = err.Error()
	}
	switch r {
	case auth.RevokeConfirmed:
		return "remote revocation of the GitHub credential: confirmed; GitHub no longer accepts it (" + notice + ").", ""
	case auth.RevokeRequested:
		return "remote revocation of the GitHub credential: requested (GitHub accepted it; " + notice + "), not confirmed yet: " + why + ". " + unrevokedAdvice(tok, "If GitHub does not carry it out, "), "requested, not confirmed yet"
	}
	return "remote revocation of the GitHub credential: not done (" + why + "). " + unrevokedAdvice(tok, ""), "not done: " + why
}

// unrevokedAdvice says how long a credential that GitHub did not
// confirm revoked keeps working, and where the user can withdraw it.
func unrevokedAdvice(tok *auth.Token, lead string) string {
	switch {
	case tok.Kind == auth.KindOAuth && tok.Expires.IsZero():
		return lead + "this OAuth App credential does not expire; withdraw it at " + settingsURL(tok.Kind) + "."
	case !tok.Expires.IsZero():
		what := "it"
		if tok.Kind == auth.KindApp {
			what = "this GitHub App credential"
		}
		return lead + what + " stops working at " + tok.Expires.Format(expiryClock) + revokeAdvice(tok.Kind) + "."
	}
	return lead + "it stops working when it expires" + revokeAdvice(tok.Kind) + "."
}

// wipeToken zeroes the credential and confirms it.
func wipeToken(tok *auth.Token) error {
	if err := tok.Secret.Wipe(); err != nil {
		return err
	}
	if !tok.Secret.Wiped() {
		return errors.New("credential still present after wipe")
	}
	return nil
}

// startBroker serves the Git broker for id on l.
func startBroker(id workspace.ID, tok *auth.Token, upstream string, l net.Listener, cfg *config.Config, log *logx.Logger, onFailure func(error)) (*broker.Broker, error) {
	tr, err := auth.NewTransport(cfg.Network.UpstreamProxy)
	if err != nil {
		return nil, err
	}
	if upstream == "" {
		upstream = githubURL
	}
	b := &broker.Broker{Owner: id.Owner, Repo: id.Repo, Upstream: upstream, Transport: tr, Log: log, OnFailure: onFailure}
	if tok != nil {
		b.Token = tok.Secret
	}
	if err := b.Check(); err != nil {
		return nil, err
	}
	go func() {
		if err := b.Serve(l); err != nil {
			log.Errorf("git broker stopped: %v", err)
		}
	}()
	log.Infof("git broker for %s (credential: %v)", id, tok != nil)
	return b, nil
}

// CrashAdvice says, for a session found stale, what its GitHub
// credential still allows: a session that did not end normally neither
// wiped nor withdrew it, and GitHub keeps accepting it until it expires
// or the user removes it (D-080, D-081). Empty when the session had no
// credential.
func CrashAdvice(st runtimedir.Stale, now time.Time) string {
	if st.Meta == nil || st.Meta.Credential == nil {
		return ""
	}
	c := st.Meta.Credential
	kind := auth.Kind(c.Kind)
	what := "a GitHub sign-in"
	switch kind {
	case auth.KindApp:
		what = "a GitHub App sign-in"
	case auth.KindOAuth:
		what = "an OAuth app sign-in"
	}
	head := fmt.Sprintf("session %s ended without finishing (%s) while it held %s. Its copy ended with the process, but nothing withdrew it from GitHub", st.ID, textsafe.Line(st.Reason, 0), what)
	switch {
	case c.Expires.IsZero():
		return head + ", and GitHub reported no expiry, so GitHub keeps accepting it until you remove it at " + settingsURL(kind) + "."
	case !c.Expires.After(now):
		return head + fmt.Sprintf("; it expired at %s, so GitHub no longer accepts it.", c.Expires.Local().Format(expiryClock))
	}
	return head + fmt.Sprintf(", so GitHub accepts it until %s (in %s); to stop it sooner, remove it at %s.", c.Expires.Local().Format(expiryClock), roundHours(c.Expires.Sub(now)), settingsURL(kind))
}

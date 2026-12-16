package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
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
func signIn(ctx context.Context, cfg *config.Config, given *auth.Flow, shown func(*auth.Code), id workspace.ID, out io.Writer, log *logx.Logger) (*auth.Token, error) {
	var flow auth.Flow
	if given != nil {
		flow = *given
	} else {
		hc, err := auth.NewHTTPClient(cfg.Network.UpstreamProxy)
		if err != nil {
			return nil, err
		}
		flow = auth.Flow{ClientID: cfg.Auth.ClientID, Scopes: cfg.Auth.Scopes, Endpoints: auth.GitHub, HTTP: hc}
	}
	if flow.ClientID == "" {
		fmt.Fprintln(out, "gitbox: GitHub sign-in is not configured (auth.client_id, DECISIONS D-011); this session can fetch public repositories only.")
		return nil, nil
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
			return nil, fmt.Errorf("GitHub sign-in: looking up %s: %w", id, err)
		}
	}
	code, err := flow.Start(ctx)
	if err != nil {
		return nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	fmt.Fprint(out, code.Describe())
	if shown != nil {
		shown(code)
		defer shown(nil)
	}
	tok, err := flow.Wait(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	if !tok.Secret.Locked() {
		log.Infof("the GitHub credential could not be locked in memory (RLIMIT_MEMLOCK); it is still excluded from core dumps")
	}
	fmt.Fprintln(out, "gitbox: signed in to GitHub. "+textsafe.Line(describeCredential(ctx, &flow, tok, id, unbound, log), textsafe.MaxText))
	return tok, nil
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

// revokeAdvice says where the user can withdraw the app's access, since
// Gitbox cannot revoke a public client's credential itself (D-012).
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

// startBroker serves the Git broker for id on a unix socket at path.
func startBroker(id workspace.ID, tok *auth.Token, upstream, path string, cfg *config.Config, log *logx.Logger, onFailure func(error)) (*broker.Broker, error) {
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
	l, err := net.Listen("unix", path)
	if err != nil {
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

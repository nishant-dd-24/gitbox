//go:build !windows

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
	flow.Log = log
	tok, g, err := flow.SignIn(ctx, id.Owner, id.Repo, func(code *auth.Code) {
		if code != nil {
			if w := auth.WiderScopes(flow.Scopes); w != "" {
				fmt.Fprintln(out, "gitbox: "+w)
			}
			fmt.Fprint(out, code.Describe())
		}
		if shown != nil {
			shown(code)
		}
	})
	if err != nil {
		return nil, nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	fmt.Fprintln(out, "gitbox: signed in to GitHub. "+textsafe.Line(g.Describe(id.String()), textsafe.MaxText))
	return tok, &flow, nil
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

func revocationReport(r auth.Revocation, err error, tok *auth.Token) (line, reason string) {
	why := ""
	if err != nil {
		why = err.Error()
	}
	return r.Report(why, tok.Kind, tok.Expires)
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
		return head + ", and GitHub reported no expiry, so GitHub keeps accepting it until you remove it at " + auth.SettingsURL(kind) + "."
	case !c.Expires.After(now):
		return head + fmt.Sprintf("; it expired at %s, so GitHub no longer accepts it.", c.Expires.Local().Format(expiryClock))
	}
	return head + fmt.Sprintf(", so GitHub accepts it until %s (in %s); to stop it sooner, remove it at %s.", c.Expires.Local().Format(expiryClock), auth.RoundHours(c.Expires.Sub(now)), auth.SettingsURL(kind))
}

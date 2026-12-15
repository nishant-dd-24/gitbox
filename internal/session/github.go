package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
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

// signIn runs GitHub device authorization. With no client ID configured
// (D-011) the session continues without a credential: the broker then
// allows fetching public repositories only, and the user is told so.
func signIn(ctx context.Context, cfg *config.Config, flow *auth.Flow, out io.Writer, log *logx.Logger) (*auth.Token, error) {
	if flow == nil {
		hc, err := auth.NewHTTPClient(cfg.Network.UpstreamProxy)
		if err != nil {
			return nil, err
		}
		flow = &auth.Flow{ClientID: cfg.Auth.ClientID, Scopes: cfg.Auth.Scopes, Endpoints: auth.GitHub, HTTP: hc}
	}
	if flow.ClientID == "" {
		fmt.Fprintln(out, "gitbox: GitHub sign-in is not configured (auth.client_id, DECISIONS D-011); this session can fetch public repositories only.")
		return nil, nil
	}
	code, err := flow.Start(ctx)
	if err != nil {
		return nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	fmt.Fprint(out, code.Describe())
	tok, err := flow.Wait(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("GitHub sign-in: %w", err)
	}
	if !tok.Secret.Locked() {
		log.Infof("the GitHub credential could not be locked in memory (RLIMIT_MEMLOCK); it is still excluded from core dumps")
	}
	if tok.Expires.IsZero() {
		fmt.Fprintln(out, "gitbox: signed in to GitHub.")
	} else {
		fmt.Fprintf(out, "gitbox: signed in to GitHub; the credential expires at %s.\n", tok.Expires.Format(expiryClock))
	}
	return tok, nil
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
func startBroker(id workspace.ID, tok *auth.Token, upstream, path string, cfg *config.Config, log *logx.Logger) (*broker.Broker, error) {
	tr, err := auth.NewTransport(cfg.Network.UpstreamProxy)
	if err != nil {
		return nil, err
	}
	if upstream == "" {
		upstream = githubURL
	}
	b := &broker.Broker{Owner: id.Owner, Repo: id.Repo, Upstream: upstream, Transport: tr, Log: log}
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

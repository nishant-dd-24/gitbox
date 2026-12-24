// Package broker is the host-side Git smart-HTTP reverse proxy (SRS §6.5,
// DESIGN §10, THREAT_MODEL S12). The sandbox's remote points at it; it
// accepts only fetch and push for the session's one repository, adds the
// credential on the host side and forwards to GitHub. It never returns a
// credential and executes nothing.
package broker

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/ratelimit"
)

// Request body limits: fetch negotiation is small, a push carries a pack.
const (
	MaxFetchBody = 256 << 20
	MaxPushBody  = 2 << 30
	maxConns     = 16
	// A fetch or push is a handful of requests (a large negotiation a few
	// dozen), so the default allows a burst of 60 and 5 a second after
	// that. Each request reaches GitHub with the user's credential, so a
	// loop in the sandbox must not spend their rate limit (PLAN 7.3).
	defaultRate  = 5
	defaultBurst = 60
	idleTimeout  = 60 * time.Second
)

// Broker forwards Git requests for one repository.
type Broker struct {
	Owner, Repo string // the authorised repository
	// Upstream is GitHub's base URL, "https://github.com". http is
	// accepted only for a loopback host (tests).
	Upstream string
	// Token is nil for anonymous access (public repositories, fetch only).
	Token     *auth.Secret
	Transport http.RoundTripper
	Log       *logx.Logger
	// Refused, if set, is told about every push the policy refuses
	// (D-039), so the user's interface can explain it.
	Refused func(*PushRefused)
	// Lost, if set, is told why GitHub could not be reached, or why its
	// answer broke off.
	Lost func(error)
	// Ended, if set, is told that GitHub does not know the credential any
	// more. That happens in the middle of a session: GitHub ends all of a
	// user's sign-ins to an app when one of them is revoked.
	Ended func()
	// Shut, if set, is told that GitHub refused a request with this status:
	// 404 to somebody who may not see the repository, and 403 to one who may
	// see it and not do that.
	Shut func(status int)
	// OnFailure, if set, is called once if the broker stops serving other
	// than by Close, or a request's handler panics (PLAN 9.2).
	OnFailure func(error)
	// Rate and Burst limit requests (requests a second after a burst);
	// zero uses the defaults.
	Rate  float64
	Burst int

	mu     sync.Mutex
	srv    *http.Server
	closed bool
	failed bool
	sem    chan struct{}
	rate   *ratelimit.Bucket
	push   policy
}

var (
	gitProtoRE = regexp.MustCompile(`^[\x20-\x7e]{1,128}$`)
	userAgtRE  = regexp.MustCompile(`^git/[\x21-\x7e]{1,100}$`)
	acceptRE   = regexp.MustCompile(`^[\x20-\x7e]{1,256}$`)
)

// Check validates the configuration before Serve.
func (b *Broker) Check() error {
	u, err := url.Parse(b.Upstream)
	if err != nil || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" {
		return fmt.Errorf("broker upstream %q is not a base URL", b.Upstream)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
			return errors.New("broker upstream must use https")
		}
	default:
		return errors.New("broker upstream must use https")
	}
	if b.Owner == "" || b.Repo == "" || b.Transport == nil || b.Log == nil {
		return errors.New("broker is not configured")
	}
	return nil
}

// Prepare readies the broker for ServeHTTP without a server of its own
// (the courier on Windows, WINDOWS.md §6.1).
func (b *Broker) Prepare() error {
	if err := b.Check(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prepare()
	return nil
}

func (b *Broker) prepare() {
	b.sem = make(chan struct{}, maxConns)
	rate, burst := b.Rate, b.Burst
	if rate <= 0 {
		rate = defaultRate
	}
	if burst < 1 {
		burst = defaultBurst
	}
	b.rate = ratelimit.New(rate, burst)
}

// Serve answers requests on l until Close.
func (b *Broker) Serve(l net.Listener) error {
	if err := b.Check(); err != nil {
		l.Close()
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		l.Close()
		return nil
	}
	b.prepare()
	b.srv = &http.Server{
		Handler:           b,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          nil,
	}
	srv := b.srv
	b.mu.Unlock()
	err := srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	b.fail(err)
	return err
}

// fail reports a failure to OnFailure, once.
func (b *Broker) fail(err error) {
	b.mu.Lock()
	first := !b.failed
	b.failed = true
	b.mu.Unlock()
	if b.Log != nil {
		b.Log.Errorf("git broker failed: %v", err)
	}
	if first && b.OnFailure != nil {
		b.OnFailure(err)
	}
}

// Close stops the broker and ends every request in flight. It is safe
// to call more than once.
func (b *Broker) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	if b.srv != nil {
		return b.srv.Close()
	}
	return nil
}

// route is a parsed, permitted request.
type route struct {
	service string // git-upload-pack or git-receive-pack
	advert  bool   // GET info/refs
}

// parse accepts exactly the four smart-HTTP requests for the authorised
// repository.
func (b *Broker) parse(r *http.Request) (route, string) {
	p := r.URL.EscapedPath()
	if r.URL.RawPath != "" && r.URL.RawPath != r.URL.Path || strings.Contains(p, "%") || strings.Contains(p, "//") {
		return route{}, "unexpected characters in the path"
	}
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) < 3 || !strings.EqualFold(parts[0], b.Owner) || !strings.EqualFold(parts[1], b.Repo+".git") {
		return route{}, "only " + b.Owner + "/" + b.Repo + " is reachable from this session"
	}
	rest := strings.Join(parts[2:], "/")
	switch {
	case rest == "info/refs" && r.Method == http.MethodGet:
		svc, ok := strings.CutPrefix(r.URL.RawQuery, "service=")
		if !ok || (svc != "git-upload-pack" && svc != "git-receive-pack") {
			return route{}, "only the smart HTTP protocol is supported"
		}
		return route{service: svc, advert: true}, ""
	case (rest == "git-upload-pack" || rest == "git-receive-pack") && r.Method == http.MethodPost:
		if r.URL.RawQuery != "" {
			return route{}, "unexpected query"
		}
		if r.Header.Get("Content-Type") != "application/x-"+rest+"-request" {
			return route{}, "unexpected content type"
		}
		if ce := r.Header.Get("Content-Encoding"); ce != "" && ce != "gzip" && ce != "identity" {
			return route{}, "unexpected content encoding"
		}
		return route{service: rest}, ""
	}
	return route{}, "only git fetch and push are supported"
}

func (b *Broker) refuse(w http.ResponseWriter, r *http.Request, status int, why string) {
	b.Log.Infof("git broker: refused %s %s: %s", r.Method, logx.Redact(r.URL.Path), why)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, "gitbox: %s\n", why)
}

// ServeHTTP checks, forwards and streams one request.
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// net/http would recover a panic and keep serving; a broker in an
	// unknown state holding a credential should not (PLAN 9.2).
	defer func() {
		if v := recover(); v != nil {
			if v != http.ErrAbortHandler {
				b.fail(fmt.Errorf("internal error: %v", v))
			}
			panic(http.ErrAbortHandler)
		}
	}()
	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
	default:
		b.refuse(w, r, http.StatusServiceUnavailable, "too many Git requests at once")
		return
	}
	if !b.rate.Allow() {
		w.Header().Set("Retry-After", "1")
		b.refuse(w, r, http.StatusTooManyRequests, "too many Git requests in a short time; wait a moment and try again")
		return
	}
	rt, why := b.parse(r)
	if why != "" {
		b.refuse(w, r, http.StatusForbidden, why)
		return
	}
	if rt.service == "git-receive-pack" && b.Token == nil {
		b.refuse(w, r, http.StatusForbidden, "pushing needs GitHub sign-in, and this session has none")
		return
	}
	limit := int64(MaxFetchBody)
	if rt.service == "git-receive-pack" {
		limit = MaxPushBody
		if !rt.advert && r.Header.Get("Content-Encoding") != "" && r.Header.Get("Content-Encoding") != "identity" {
			b.refuse(w, r, http.StatusForbidden, "compressed push requests are not supported")
			return
		}
	}
	target := b.Upstream + "/" + b.Owner + "/" + b.Repo + ".git/"
	var body io.Reader = http.NoBody
	if rt.advert {
		target += "info/refs?service=" + rt.service
	} else {
		target += rt.service
		body = http.MaxBytesReader(w, r.Body, limit)
		if rt.service == "git-receive-pack" {
			var ok bool
			if body, ok = b.checkPush(w, r, body); !ok {
				return
			}
		}
	}
	up, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		b.refuse(w, r, http.StatusBadGateway, "cannot build the upstream request")
		return
	}
	if !rt.advert {
		up.ContentLength = r.ContentLength
		up.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		if ce := r.Header.Get("Content-Encoding"); ce != "" {
			up.Header.Set("Content-Encoding", ce)
		}
	}
	if v := r.Header.Get("Git-Protocol"); gitProtoRE.MatchString(v) {
		up.Header.Set("Git-Protocol", v)
	}
	if v := r.Header.Get("Accept"); acceptRE.MatchString(v) {
		up.Header.Set("Accept", v)
	}
	ua := r.Header.Get("User-Agent")
	if !userAgtRE.MatchString(ua) {
		ua = "git/gitbox"
	}
	up.Header.Set("User-Agent", ua)
	if b.Token != nil {
		if err := b.Token.Use(func(tok []byte) error {
			raw := make([]byte, 0, len("x-access-token:")+len(tok))
			raw = append(append(raw, "x-access-token:"...), tok...)
			enc := make([]byte, base64.StdEncoding.EncodedLen(len(raw)))
			base64.StdEncoding.Encode(enc, raw)
			up.Header.Set("Authorization", "Basic "+string(enc))
			clear(raw)
			clear(enc)
			return nil
		}); err != nil {
			b.refuse(w, r, http.StatusForbidden, "the session's GitHub credential has been wiped")
			return
		}
	}
	resp, err := b.Transport.RoundTrip(up)
	up.Header.Del("Authorization")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			b.refuse(w, r, http.StatusRequestEntityTooLarge, "request too large")
			return
		}
		if b.Lost != nil {
			b.Lost(err)
		}
		b.refuse(w, r, http.StatusBadGateway, "cannot reach GitHub")
		return
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized && b.Token != nil:
		// GitHub says 404 to a user without access, and 401 only to a
		// credential that it does not know. Never pass 401 on: git would
		// ask for a password inside the sandbox.
		if b.Ended != nil {
			b.Ended()
		}
		b.refuse(w, r, http.StatusForbidden, "GitHub no longer accepts this session's sign-in. It ends when another Gitbox session of the same account ends; to sign in again, start a new session")
		return
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound:
		if b.Shut != nil {
			b.Shut(resp.StatusCode)
		}
		msg := "GitHub refused access to " + b.Owner + "/" + b.Repo
		if b.Token == nil {
			msg += " (no GitHub sign-in in this session)"
		}
		b.refuse(w, r, http.StatusForbidden, msg)
		return
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		b.refuse(w, r, http.StatusBadGateway, "GitHub answered with a redirect, which is not followed")
		return
	}
	for _, h := range []string{"Content-Type", "Cache-Control", "Expires", "Pragma"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	var src io.Reader = resp.Body
	if rt.advert && rt.service == "git-receive-pack" && resp.StatusCode == http.StatusOK {
		// The ref list is read whole: the push policy compares every
		// push with it (D-039).
		adv, err := io.ReadAll(io.LimitReader(resp.Body, maxAdvertBody+1))
		if err != nil || len(adv) > maxAdvertBody {
			b.refuse(w, r, http.StatusBadGateway, "cannot read GitHub's list of refs")
			return
		}
		if err := b.push.recordAdvert(adv); err != nil {
			b.refuse(w, r, http.StatusBadGateway, "GitHub's list of refs is unreadable: "+err.Error())
			return
		}
		src = bytes.NewReader(adv)
	}
	w.WriteHeader(resp.StatusCode)
	n, err := io.Copy(flushWriter{w}, src)
	if err != nil {
		b.Log.Infof("git broker: %s %s: stream ended after %d bytes: %v", r.Method, rt.service, n, err)
		if b.Lost != nil {
			b.Lost(err)
		}
		return
	}
	b.Log.Debugf("git broker: %s %s -> %d (%d bytes)", r.Method, rt.service, resp.StatusCode, n)
}

// checkPush reads the command list of a push and applies the policy. It
// returns the body to forward, or false when it has answered the request.
func (b *Broker) checkPush(w http.ResponseWriter, r *http.Request, body io.Reader) (io.Reader, bool) {
	br := bufio.NewReader(body)
	req, err := ReadCommands(br)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			b.refuse(w, r, http.StatusRequestEntityTooLarge, "request too large")
		} else {
			b.refuse(w, r, http.StatusForbidden, "unreadable push request: "+err.Error())
		}
		return nil, false
	}
	err = b.push.check(req.Commands)
	if err == nil {
		for _, c := range req.Commands {
			b.Log.Infof("git broker: push %s", c)
		}
		return io.MultiReader(bytes.NewReader(req.Raw), br), true
	}
	var pr *PushRefused
	if !errors.As(err, &pr) {
		b.refuse(w, r, http.StatusForbidden, err.Error())
		return nil, false
	}
	for _, f := range pr.Refusals {
		b.Log.Infof("git broker: refused push %s: %s", f.Command, f.Reason)
	}
	if b.Refused != nil {
		b.Refused(pr)
	}
	// Git sends the whole pack before it reads the answer.
	_, _ = io.Copy(io.Discard, br)
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(refusalResult(pr, req.Commands, req.Sideband()))
	return nil, false
}

// flushWriter flushes after every write so progress reaches git promptly.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}

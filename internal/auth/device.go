package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/version"
)

// Endpoints are the device-flow URLs (RFC 8628 as implemented by GitHub).
type Endpoints struct {
	DeviceCode  string
	AccessToken string
	// API is GitHub's REST API root, used to look up the repository's
	// number before sign-in and what the credential reaches after it.
	API string
}

// GitHub is the production endpoint set.
var GitHub = Endpoints{
	DeviceCode:  "https://github.com/login/device/code",
	AccessToken: "https://github.com/login/oauth/access_token",
	API:         "https://api.github.com",
}

// Errors the caller can tell apart.
var (
	ErrDenied   = errors.New("sign-in was denied on GitHub")
	ErrExpired  = errors.New("the sign-in code expired before it was used")
	ErrNoClient = errors.New("GitHub sign-in is not configured: set auth.client_id in config.json (DECISIONS D-011)")
)

// ErrUnreachable: no connection to GitHub came about.
var ErrUnreachable = errors.New("cannot reach GitHub")

type unreachable struct {
	what string
	err  error
}

func (u unreachable) Error() string        { return u.what + ": " + u.err.Error() }
func (u unreachable) Unwrap() error        { return u.err }
func (u unreachable) Is(target error) bool { return target == ErrUnreachable }

// RequestTimeout bounds one request to GitHub's sign-in and API addresses.
const RequestTimeout = 30 * time.Second

// Flow runs one device authorization.
type Flow struct {
	ClientID string
	Scopes   []string
	// RepositoryID, when not zero, is sent with the token request so a
	// GitHub App's credential reaches that repository only (D-040).
	RepositoryID int64
	Endpoints    Endpoints
	// HTTP must not follow redirects; NewHTTPClient builds a suitable one.
	HTTP *http.Client
	// Sleep waits between polls; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
	// Log hears what was asked for and what came of it; may be nil.
	Log *logx.Logger
}

// Code is what the user needs to authorise the device.
type Code struct {
	UserCode        string
	VerificationURI string
	Expires         time.Time
	Interval        time.Duration
	deviceCode      string
}

// Token is the result of a successful flow.
type Token struct {
	Secret  *Secret
	Type    string
	Kind    Kind
	Scopes  []string
	Expires time.Time // zero when the token does not expire
}

// Kind says what kind of app issued a token, read from its prefix.
type Kind string

const (
	KindApp     Kind = "github-app" // ghu_: GitHub App user token
	KindOAuth   Kind = "oauth-app"  // gho_: OAuth App token
	KindUnknown Kind = "unknown"
)

func kindOf(tok []byte) Kind {
	switch {
	case bytes.HasPrefix(tok, []byte("ghu_")):
		return KindApp
	case bytes.HasPrefix(tok, []byte("gho_")):
		return KindOAuth
	}
	return KindUnknown
}

var (
	userCodeRE = regexp.MustCompile(`^[A-Z0-9-]{4,32}$`)
	tokenRE    = regexp.MustCompile(`^[A-Za-z0-9_]{20,255}$`)
	errCodeRE  = regexp.MustCompile(`^[a-z_]{1,64}$`)
	// The device code is opaque; bound it to printable non-space ASCII.
	deviceCodeRE = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)
)

const (
	maxBody         = 64 << 10
	defaultInterval = 5 * time.Second
	slowDownStep    = 5 * time.Second
)

// NewTransport returns the transport for host-side requests to GitHub:
// TLS verified, the host environment's proxy variables ignored, and the
// configured upstream proxy (http://host:port) when set (D-033).
func NewTransport(upstream string) (*http.Transport, error) {
	tr := &http.Transport{
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 10 * time.Minute,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		Proxy:                 nil,
	}
	if upstream != "" {
		u, err := url.Parse(upstream)
		if err != nil || u.Scheme != "http" || u.Host == "" {
			return nil, fmt.Errorf("upstream proxy %q: want http://host:port", upstream)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return tr, nil
}

// NoRedirect makes a client return redirects instead of following them.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// NewHTTPClient returns a client for GitHub's auth endpoints: the
// transport of NewTransport, no redirects and a 30 s request timeout.
func NewHTTPClient(upstream string) (*http.Client, error) {
	tr, err := NewTransport(upstream)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second, CheckRedirect: NoRedirect}, nil
}

func (f *Flow) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// Pause waits as long as d, unless ctx ends first.
func (f *Flow) Pause(ctx context.Context, d time.Duration) error { return f.sleep(ctx, d) }

func (f *Flow) sleep(ctx context.Context, d time.Duration) error {
	if f.Sleep != nil {
		return f.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-t.C:
		return nil
	}
}

// post sends a form and returns the response body, which the caller zeroes.
func (f *Flow) post(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "gitbox/"+version.Version)
	resp, err := f.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, context.Cause(ctx)
		}
		// The URL holds no secret; the error is safe to show.
		return 0, nil, unreachable{"cannot reach GitHub", err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		zero(body)
		if ctx.Err() != nil {
			return 0, nil, context.Cause(ctx)
		}
		return 0, nil, unreachable{"the connection to GitHub broke off", err}
	}
	if len(body) > maxBody {
		zero(body)
		return 0, nil, errors.New("GitHub's response is too large")
	}
	return resp.StatusCode, body, nil
}

// errUnknownClient is what GitHub's 404 means here: there is no app with
// this client ID.
var errUnknownClient = errors.New("GitHub knows no app with the client ID in auth.client_id; check it in the configuration")

// Start requests a device code.
func (f *Flow) Start(ctx context.Context) (*Code, error) {
	if f.ClientID == "" {
		return nil, ErrNoClient
	}
	form := url.Values{"client_id": {f.ClientID}}
	if len(f.Scopes) > 0 {
		form.Set("scope", strings.Join(f.Scopes, " "))
	}
	status, body, err := f.post(ctx, f.Endpoints.DeviceCode, form)
	if err != nil {
		return nil, err
	}
	defer zero(body)
	var r struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("GitHub's device-code response (HTTP %d) is not valid JSON", status)
	}
	if r.Error != "" {
		if status == http.StatusNotFound || r.Error == "Not Found" {
			return nil, errUnknownClient // a page for people, not a code
		}
		return nil, githubError(r.Error)
	}
	if status == http.StatusNotFound {
		return nil, errUnknownClient
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("GitHub refused the device-code request (HTTP %d)", status)
	}
	if !deviceCodeRE.MatchString(r.DeviceCode) || !userCodeRE.MatchString(r.UserCode) {
		return nil, errors.New("GitHub's device-code response is malformed")
	}
	if err := f.checkVerificationURI(r.VerificationURI); err != nil {
		return nil, err
	}
	if r.ExpiresIn <= 0 || r.ExpiresIn > 3600 {
		return nil, fmt.Errorf("GitHub's device code has an implausible lifetime (%d s)", r.ExpiresIn)
	}
	interval := time.Duration(r.Interval) * time.Second
	if interval < defaultInterval {
		interval = defaultInterval
	}
	return &Code{
		UserCode:        r.UserCode,
		VerificationURI: r.VerificationURI,
		Expires:         f.now().Add(time.Duration(r.ExpiresIn) * time.Second),
		Interval:        interval,
		deviceCode:      r.DeviceCode,
	}, nil
}

// checkVerificationURI accepts only an https URL on the device-code
// endpoint's own host, so a tampered response cannot send the user to
// another site (scheme follows the endpoint for loopback tests).
func (f *Flow) checkVerificationURI(s string) error {
	ep, err := url.Parse(f.Endpoints.DeviceCode)
	if err != nil {
		return err
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != ep.Scheme || u.Host != ep.Host || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("GitHub's verification address is not on " + ep.Host)
	}
	return nil
}

// maxPause is the longest pause between two polls while GitHub cannot be
// reached.
const maxPause = 30 * time.Second

// Wait polls until the user authorises the device, denies it, the code
// expires or ctx ends (Ctrl-C). A network that is gone for a moment does
// not end it: the code goes on working, and the user may have typed it
// already. Meanwhile it asks less and less often (RFC 8628, section 3.5).
func (f *Flow) Wait(ctx context.Context, c *Code) (*Token, error) {
	pause := c.Interval
	interval := pause
	var lost error // why the last poll got no answer
	form := url.Values{
		"client_id":   {f.ClientID},
		"device_code": {c.deviceCode},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	if f.RepositoryID > 0 {
		form.Set("repository_id", strconv.FormatInt(f.RepositoryID, 10))
	}
	for {
		if !f.now().Add(pause).Before(c.Expires) {
			if lost != nil {
				return nil, lost
			}
			return nil, ErrExpired
		}
		if err := f.sleep(ctx, pause); err != nil {
			return nil, err
		}
		status, body, err := f.post(ctx, f.Endpoints.AccessToken, form)
		if err == nil && status >= http.StatusInternalServerError {
			zero(body)
			err = unreachable{"GitHub has a problem", fmt.Errorf("HTTP %d", status)}
		}
		if ctx.Err() == nil && errors.Is(err, ErrUnreachable) {
			lost, pause = err, min(2*pause, max(interval, maxPause))
			continue
		}
		if err != nil {
			return nil, err
		}
		tok, next, err := parseTokenResponse(status, body, interval)
		zero(body)
		if err != nil || tok != nil {
			return tok, err
		}
		lost, interval, pause = nil, next, next
	}
}

// parseTokenResponse returns a token, or the interval for the next poll
// while authorisation is pending.
func parseTokenResponse(status int, body []byte, interval time.Duration) (*Token, time.Duration, error) {
	var r struct {
		AccessToken  json.RawMessage `json:"access_token"`
		RefreshToken json.RawMessage `json:"refresh_token"`
		TokenType    string          `json:"token_type"`
		Scope        string          `json:"scope"`
		ExpiresIn    int             `json:"expires_in"`
		Error        string          `json:"error"`
		Interval     int             `json:"interval"`
	}
	err := json.Unmarshal(body, &r)
	// The refresh token is never kept (D-033).
	defer zero(r.RefreshToken)
	defer zero(r.AccessToken)
	if err != nil {
		return nil, 0, fmt.Errorf("GitHub's token response (HTTP %d) is not valid JSON", status)
	}
	switch r.Error {
	case "":
	case "authorization_pending":
		return nil, interval, nil
	case "slow_down":
		next := interval + slowDownStep
		if s := time.Duration(r.Interval) * time.Second; s > next {
			next = s
		}
		return nil, next, nil
	case "expired_token":
		return nil, 0, ErrExpired
	case "access_denied":
		return nil, 0, ErrDenied
	default:
		return nil, 0, githubError(r.Error)
	}
	if status != http.StatusOK {
		return nil, 0, fmt.Errorf("GitHub refused the token request (HTTP %d)", status)
	}
	raw := r.AccessToken
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' || !tokenRE.Match(raw[1:len(raw)-1]) {
		return nil, 0, errors.New("GitHub's token response holds no usable token")
	}
	if !strings.EqualFold(r.TokenType, "bearer") {
		return nil, 0, fmt.Errorf("unexpected token type %q", r.TokenType)
	}
	sec, err := NewSecret(raw[1 : len(raw)-1])
	if err != nil {
		return nil, 0, err
	}
	t := &Token{Secret: sec, Type: "bearer", Kind: kindOf(raw[1 : len(raw)-1])}
	if r.Scope != "" {
		t.Scopes = strings.Split(r.Scope, ",")
	}
	if r.ExpiresIn > 0 {
		t.Expires = time.Now().Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	return t, 0, nil
}

// githubError turns an OAuth error code into a message, never echoing
// anything but a plain error code.
func githubError(code string) error {
	switch code {
	case "device_flow_disabled":
		return errors.New("the configured GitHub app does not allow device sign-in (enable Device Flow in its settings)")
	case "incorrect_client_credentials", "invalid_client", "unauthorized_client":
		return errors.New("GitHub does not recognise auth.client_id")
	case "unsupported_grant_type", "incorrect_device_code":
		return fmt.Errorf("GitHub rejected the sign-in request (%s)", code)
	}
	if errCodeRE.MatchString(code) {
		return fmt.Errorf("GitHub returned error %s", code)
	}
	return errors.New("GitHub returned an error that Gitbox does not know")
}

// Describe returns the lines to show the user for c.
func (c *Code) Describe() string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Sign in to GitHub on your phone, not on this computer:\n")
	fmt.Fprintf(&b, "  open    %s\n", c.VerificationURI)
	fmt.Fprintf(&b, "  enter   %s\n", c.UserCode)
	fmt.Fprintf(&b, "The code expires at %s. Press Ctrl-C to cancel.\n", c.Expires.Format("15:04"))
	return b.String()
}

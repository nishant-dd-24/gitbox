package web

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	t      *testing.T
	s      *Server
	clk    *clock
	codes  []string
	api    []string
	cl     *http.Client
	base   string
	cookie *http.Cookie
	csrf   string
	seen   []string // every response body, to check no secret leaks
}

func newRig(t *testing.T) *rig { t.Helper(); return newRigWith(t, func(*Config) {}) }

func newRigWith(t *testing.T, mod func(*Config)) *rig {
	t.Helper()
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	r := &rig{t: t, clk: &clock{t: time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)}}
	var mu sync.Mutex
	conf := Config{RuntimeDir: dir, Now: r.clk.now,
		NewCode: func(_, code string) { mu.Lock(); r.codes = append(r.codes, code); mu.Unlock() },
		API: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.api = append(r.api, req.Method+" "+req.URL.Path)
			io.WriteString(w, "api")
		})}
	mod(&conf)
	s, err := Listen(conf)
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { s.Close() })
	r.s = s
	r.base = "http://127.0.0.1:" + strconv.Itoa(s.Port())
	r.cl = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return r
}

func (r *rig) do(method, path string, hdr map[string]string, body string) (*http.Response, string) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.base+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	if r.cookie != nil {
		req.AddCookie(r.cookie)
	}
	resp, err := r.cl.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r.seen = append(r.seen, string(b))
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			r.t.Errorf("%s %s sent %s", method, path, k)
		}
	}
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		r.t.Errorf("%s %s lacks the security headers", method, path)
	}
	return resp, string(b)
}

var tokenRE = regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`)

func (r *rig) launchToken() string {
	r.t.Helper()
	fsafetest.CheckPrivate(r.t, r.s.LaunchPath())
	b, _ := os.ReadFile(r.s.LaunchPath())
	if !strings.Contains(string(b), `action="`+r.base+`/auth"`) {
		r.t.Errorf("launch file posts elsewhere:\n%s", b)
	}
	m := tokenRE.FindStringSubmatch(string(b))
	if m == nil {
		r.t.Fatalf("no token in the launch file:\n%s", b)
	}
	return m[1]
}

func (r *rig) signIn() {
	r.t.Helper()
	tok := r.launchToken()
	resp, body := r.do("POST", "/auth", map[string]string{"Origin": "null"}, "t="+tok)
	if resp.StatusCode != 200 || !strings.Contains(body, `content="0;url=/"`) {
		r.t.Fatalf("sign-in: %d %s", resp.StatusCode, body)
	}
	cs := resp.Cookies()
	if len(cs) != 1 {
		r.t.Fatalf("cookies %v", cs)
	}
	c := cs[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" ||
		!strings.HasPrefix(c.Name, "gitbox-"+strconv.Itoa(r.s.Port())+"-") || len(c.Value) != 64 || c.Value == tok {
		r.t.Errorf("cookie %+v", c)
	}
	r.cookie = c
	_, js := r.do("GET", "/api/session", nil, "")
	m := regexp.MustCompile(`"csrf":"([0-9a-f]{64})"`).FindStringSubmatch(js)
	if m == nil {
		r.t.Fatalf("session %s", js)
	}
	r.csrf = m[1]
}

func TestListensOnLoopbackOnly(t *testing.T) {
	r := newRig(t)
	a := r.s.ln.Addr().(*net.TCPAddr)
	if !a.IP.Equal(net.IPv4(127, 0, 0, 1)) || a.Port == 0 {
		t.Errorf("listening on %v", a)
	}
	// A fixed port that is taken fails closed.
	_, err := Listen(Config{Port: r.s.Port(), RuntimeDir: t.TempDir()})
	if !errors.Is(err, ErrPortInUse) || !strings.Contains(err.Error(), "no other port is tried") {
		t.Errorf("taken port: %v", err)
	}
	if _, err := Listen(Config{Port: 70000, RuntimeDir: t.TempDir()}); err == nil {
		t.Error("port 70000 accepted")
	}
	if len(r.codes) != 1 || !regexp.MustCompile(`^[A-HJ-NP-Z2-9]{3} [A-HJ-NP-Z2-9]{3} [A-HJ-NP-Z2-9]{3}$`).MatchString(r.codes[0]) {
		t.Errorf("codes %q", r.codes)
	}
}

func TestEverythingNeedsTheSignIn(t *testing.T) {
	r := newRig(t)
	resp, _ := r.do("GET", "/", nil, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("/ without a cookie: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, p := range []string{"/api/session", "/api/status", "/index.html", "/main.js"} {
		resp, body := r.do("GET", p, nil, "")
		if p == "/index.html" {
			if resp.StatusCode != http.StatusSeeOther {
				t.Errorf("%s: %d", p, resp.StatusCode)
			}
			continue
		}
		if resp.StatusCode != http.StatusUnauthorized || body != "" {
			t.Errorf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
	if resp, body := r.do("GET", "/login", nil, ""); resp.StatusCode != 200 || !strings.Contains(body, `action="/auth"`) {
		t.Errorf("/login: %d", resp.StatusCode)
	}
	// A guessed cookie is no cookie.
	r.cookie = &http.Cookie{Name: r.s.cookieName, Value: strings.Repeat("0", 64)}
	if resp, _ := r.do("GET", "/api/session", nil, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("guessed cookie: %d", resp.StatusCode)
	}
	if len(r.api) != 0 {
		t.Errorf("the API was reached: %v", r.api)
	}
}

func TestHostMustBeExact(t *testing.T) {
	r := newRig(t)
	r.signIn()
	for _, h := range []string{"localhost:" + strconv.Itoa(r.s.Port()), "evil.example:" + strconv.Itoa(r.s.Port()), "127.0.0.1", "127.0.0.1:1"} {
		resp, _ := r.do("GET", "/api/session", map[string]string{"Host": h}, "")
		if resp.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("Host %s: %d", h, resp.StatusCode)
		}
	}
	// Even the sign-in refuses a rebound name.
	r2 := newRig(t)
	resp, _ := r2.do("POST", "/auth", map[string]string{"Host": "attacker.example:" + strconv.Itoa(r2.s.Port()), "Origin": "null"}, "t="+r2.launchToken())
	if resp.StatusCode != http.StatusMisdirectedRequest || len(resp.Cookies()) != 0 {
		t.Errorf("rebound sign-in: %d", resp.StatusCode)
	}
}

func TestLaunchTokenWorksOnce(t *testing.T) {
	r := newRig(t)
	tok := r.launchToken()
	r.signIn()
	if _, err := os.Stat(r.s.LaunchPath()); !os.IsNotExist(err) {
		t.Error("the launch file outlived its token")
	}
	jar := r.cookie
	r.cookie = nil
	resp, body := r.do("POST", "/auth", map[string]string{"Origin": "null"}, "t="+tok)
	if resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 || !strings.Contains(body, "already used, it expired, or it is wrong") {
		t.Errorf("replay: %d %s", resp.StatusCode, body)
	}
	r.cookie = jar
	if resp, _ := r.do("GET", "/", nil, ""); resp.StatusCode != 200 {
		t.Errorf("signed in, / is %d", resp.StatusCode)
	}
	// No answer ever carries the token or the cookie's value.
	for _, b := range r.seen {
		if strings.Contains(b, tok) || strings.Contains(b, jar.Value) {
			t.Errorf("a response leaked a secret: %q", b)
		}
	}
}

func TestSignInRefusals(t *testing.T) {
	r := newRig(t)
	tok := r.launchToken()
	if resp, _ := r.do("GET", "/auth?t="+tok, nil, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /auth: %d", resp.StatusCode)
	}
	if resp, _ := r.do("POST", "/auth", map[string]string{"Origin": "https://evil.example"}, "t="+tok); resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
		t.Errorf("other origin: %d", resp.StatusCode)
	}
	if resp, _ := r.do("POST", "/auth", map[string]string{"Origin": "null"}, "t="+strings.Repeat("a", 64)); resp.StatusCode != http.StatusForbidden {
		t.Errorf("wrong token: %d", resp.StatusCode)
	}
	r.clk.add(TokenTTL + time.Second)
	if resp, _ := r.do("POST", "/auth", map[string]string{"Origin": "null"}, "t="+tok); resp.StatusCode != http.StatusForbidden {
		t.Errorf("expired token: %d", resp.StatusCode)
	}
}

func TestShortCode(t *testing.T) {
	r := newRig(t)
	code := r.codes[0]
	own := map[string]string{"Origin": r.base}
	// GitHub's code, which is on the screen at about the same time, has
	// another form (UX-17).
	if !regexp.MustCompile(`^[A-Z2-9]{3} [A-Z2-9]{3} [A-Z2-9]{3}$`).MatchString(code) {
		t.Fatalf("the code %q", code)
	}
	// Typed in lower case, without the spaces: still the code.
	resp, _ := r.do("POST", "/auth", own, "code="+url.QueryEscape(strings.ToLower(strings.ReplaceAll(code, " ", ""))))
	if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		t.Fatalf("code: %d", resp.StatusCode)
	}
	// Spent with the token: the launch file no longer works either.
	if _, err := os.Stat(r.s.LaunchPath()); !os.IsNotExist(err) {
		t.Error("the launch file outlived the code")
	}

	r = newRig(t)
	code = r.codes[0]
	own = map[string]string{"Origin": r.base}
	for i := 0; i < codeTries; i++ {
		resp, _ := r.do("POST", "/auth", own, "code=AAAA-AAAA")
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("wrong code %d: %d", i, resp.StatusCode)
		}
	}
	if resp, _ := r.do("POST", "/auth", own, "code="+url.QueryEscape(code)); resp.StatusCode != http.StatusForbidden {
		t.Errorf("the code still worked after %d wrong ones", codeTries)
	}
	// Opening the sign-in page prints a new code, at most once a minute.
	r.do("GET", "/login", nil, "")
	r.do("GET", "/login", nil, "")
	if len(r.codes) != 2 {
		t.Fatalf("codes after reopening: %q", r.codes)
	}
	if resp, _ := r.do("POST", "/auth", own, "code="+url.QueryEscape(r.codes[1])); resp.StatusCode != 200 {
		t.Errorf("the new code: %d", resp.StatusCode)
	}
	r.clk.add(2 * time.Minute)
	r.do("GET", "/login", nil, "")
	if len(r.codes) != 3 {
		t.Errorf("no new code a minute later: %q", r.codes)
	}
}

// A page of another site, or one in a sandboxed frame, cannot use up the
// tries of the code, nor sign in with it.
func TestOtherPagesCannotUseUpTheCode(t *testing.T) {
	r := newRig(t)
	code := r.codes[0]
	for name, hdr := range map[string]map[string]string{
		"null origin":    {"Origin": "null"},
		"null, same":     {"Origin": "null", "Sec-Fetch-Site": "same-origin"},
		"other site":     {"Origin": "null", "Sec-Fetch-Site": "cross-site"},
		"same site":      {"Sec-Fetch-Site": "same-site"},
		"another origin": {"Origin": "https://evil.example"},
	} {
		for i := 0; i <= codeTries; i++ {
			if resp, _ := r.do("POST", "/auth", hdr, "code=AAAA-AAAA"); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s: wrong code %d", name, resp.StatusCode)
			}
		}
		if resp, _ := r.do("POST", "/auth", hdr, "code="+url.QueryEscape(code)); resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
			t.Errorf("%s: the right code %d", name, resp.StatusCode)
		}
	}
	// The sign-in page lets the browser name it as the origin.
	if resp, _ := r.do("GET", "/login", nil, ""); resp.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("sign-in page: Referrer-Policy %q", resp.Header.Get("Referrer-Policy"))
	}
	if resp, _ := r.do("POST", "/auth", map[string]string{"Origin": r.base, "Sec-Fetch-Site": "same-origin"}, "code="+url.QueryEscape(code)); resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		t.Errorf("the user's own try: %d", resp.StatusCode)
	}
}

func TestChangesNeedOriginAndCSRF(t *testing.T) {
	r := newRig(t)
	r.signIn()
	own := r.base
	for _, c := range []struct {
		hdr  map[string]string
		pass bool
	}{
		{map[string]string{}, false},
		{map[string]string{"Origin": own}, false},
		{map[string]string{csrfHeader: r.csrf}, false},
		{map[string]string{"Origin": "http://localhost:" + strconv.Itoa(r.s.Port()), csrfHeader: r.csrf}, false},
		{map[string]string{"Origin": own, csrfHeader: strings.Repeat("0", 64)}, false},
		{map[string]string{"Origin": own, csrfHeader: r.csrf}, true},
	} {
		n := len(r.api)
		resp, _ := r.do("POST", "/api/checkpoint", c.hdr, "")
		if got := len(r.api) > n; got != c.pass || (c.pass != (resp.StatusCode == 200)) {
			t.Errorf("%v: status %d, reached %v", c.hdr, resp.StatusCode, got)
		}
	}
	// A read another site starts is refused too.
	if resp, _ := r.do("GET", "/api/status", map[string]string{"Sec-Fetch-Site": "cross-site"}, ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site read: %d", resp.StatusCode)
	}
	if resp, _ := r.do("GET", "/api/status", map[string]string{"Sec-Fetch-Site": "same-origin"}, ""); resp.StatusCode != 200 {
		t.Errorf("own read: %d", resp.StatusCode)
	}
}

func TestIdleSessionEnds(t *testing.T) {
	r := newRig(t)
	r.signIn()
	r.clk.add(DefaultIdle - time.Minute)
	if resp, _ := r.do("GET", "/api/session", nil, ""); resp.StatusCode != 200 {
		t.Fatalf("before idle: %d", resp.StatusCode)
	}
	r.clk.add(DefaultIdle - time.Minute) // used a minute ago counts
	if resp, _ := r.do("GET", "/api/session", nil, ""); resp.StatusCode != 200 {
		t.Fatalf("still in use: %d", resp.StatusCode)
	}
	r.clk.add(DefaultIdle + time.Second)
	if resp, _ := r.do("GET", "/api/session", nil, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("after idle: %d", resp.StatusCode)
	}
	// And it does not come back.
	r.clk.add(-DefaultIdle)
	if resp, _ := r.do("GET", "/api/session", nil, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an ended session came back: %d", resp.StatusCode)
	}
}

func TestOnlyTheEmbeddedPage(t *testing.T) {
	r := newRig(t)
	r.signIn()
	for _, p := range []string{"/../go.mod", "/%2e%2e/assets.go", "/assets.go", "/nothing.js", "//etc/passwd"} {
		resp, _ := r.do("GET", p, nil, "")
		if resp.StatusCode == 200 {
			t.Errorf("%s was served", p)
		}
	}
	resp, body := r.do("GET", "/fonts/IBMPlexSans-Regular.woff2", nil, "")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "font/woff2" || !strings.HasPrefix(body, "wOF2") {
		t.Errorf("font: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	r.s.Close()
	if _, err := os.Stat(r.s.LaunchPath()); !os.IsNotExist(err) {
		t.Error("the launch file outlived the server")
	}
}

// A student works in Visual Studio, not on the page: it stays open while
// somebody uses the PC, and ends once nobody does (UX-23).
func TestPageLastsWhileThePCIsUsed(t *testing.T) {
	var mu sync.Mutex
	since, broken := time.Duration(0), error(nil)
	set := func(d time.Duration, err error) { mu.Lock(); since, broken = d, err; mu.Unlock() }
	r := newRigWith(t, func(c *Config) {
		c.Idle = 15 * time.Minute
		c.SinceInput = func() (time.Duration, error) { mu.Lock(); defer mu.Unlock(); return since, broken }
	})
	open := func() bool { resp, _ := r.do("GET", "/api/session", nil, ""); return resp.StatusCode == 200 }
	// look is what watchIdle does, without a request.
	look := func() { r.s.mu.Lock(); r.s.idleLocked(); r.s.mu.Unlock() }
	r.signIn()
	for i := 0; i < 9; i++ { // 90 minutes in Visual Studio
		r.clk.add(10 * time.Minute)
		set(2*time.Second, nil)
		look()
	}
	if !open() {
		t.Fatal("the page ended while somebody used the PC")
	}
	r.clk.add(16 * time.Minute)
	set(16*time.Minute, nil)
	if open() {
		t.Error("nobody has used the PC for 16 minutes, and the page is still open")
	}
	r.s.issue(true)
	r.signIn()
	r.clk.add(16 * time.Minute)
	set(0, errors.New("no desktop"))
	if open() {
		t.Error("open for ever where nothing can be measured")
	}
}

// After a break one click opens the page again. Nothing secret goes through
// the page that asks, and no other page may ask.
func TestOpenAgain(t *testing.T) {
	var opened []string
	var fails error
	r := newRigWith(t, func(c *Config) {
		c.Reopen = func(p string) error {
			b, _ := os.ReadFile(p)
			opened = append(opened, string(b))
			return fails
		}
	})
	own := map[string]string{"Origin": r.base, "Sec-Fetch-Site": "same-origin"}
	r.signIn()
	r.clk.add(DefaultIdle + time.Second)
	r.do("GET", "/api/session", nil, "")
	codes := len(r.codes)
	resp, page := r.do("GET", "/login", nil, "")
	if resp.StatusCode != 200 || !strings.Contains(page, "This page took a break") || !strings.Contains(page, "Open it again") || resp.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("the page after a break: %d %s", resp.StatusCode, page)
	}
	if len(r.codes) != codes {
		t.Error("a code was printed that nobody needs")
	}
	for name, hdr := range map[string]map[string]string{
		"another site": {"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"},
		"a file":       {"Origin": "null"},
		"nobody":       {},
		"another port": {"Origin": "http://127.0.0.1:1", "Sec-Fetch-Site": "same-site"},
	} {
		if resp, _ := r.do("POST", "/reopen", hdr, ""); resp.StatusCode != http.StatusForbidden || len(opened) != 0 {
			t.Errorf("%s could open a window: %d", name, resp.StatusCode)
		}
	}
	if resp, _ := r.do("GET", "/reopen", own, ""); resp.StatusCode != http.StatusMethodNotAllowed || len(opened) != 0 {
		t.Errorf("a read opened a window: %d", resp.StatusCode)
	}
	resp, body := r.do("POST", "/reopen", own, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login?opened" || len(opened) != 1 {
		t.Fatalf("open it again: %d %q, %d opened", resp.StatusCode, resp.Header.Get("Location"), len(opened))
	}
	tok := regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`).FindStringSubmatch(opened[0])
	if tok == nil || strings.Contains(body, tok[1]) || len(r.codes) != codes {
		t.Fatalf("the launch file has no token, or the page or the window has it: %q %q", body, r.codes)
	}
	r.do("POST", "/reopen", own, "") // pressed twice
	if len(opened) != 1 {
		t.Error("two windows for a double click")
	}
	if _, page := r.do("GET", "/login?opened", nil, ""); !strings.Contains(page, "opened in another tab") {
		t.Errorf("the first tab: %s", page)
	}
	resp, _ = r.do("POST", "/auth", map[string]string{"Origin": "null"}, "t="+tok[1])
	if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		t.Fatalf("the new launch file: %d", resp.StatusCode)
	}
	r.cookie = resp.Cookies()[0]
	if resp, _ := r.do("GET", "/login?opened", nil, ""); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Errorf("the first tab, loaded again: %d", resp.StatusCode)
	}
	// No browser opens: now the window has the code.
	r.clk.add(DefaultIdle + time.Second)
	r.cookie, fails = nil, errors.New("no browser")
	if resp, _ := r.do("POST", "/reopen", own, ""); resp.Header.Get("Location") != "/login?code" || len(r.codes) != codes+1 {
		t.Fatalf("without a browser: %q, %q", resp.Header.Get("Location"), r.codes)
	}
	if _, page := r.do("GET", "/login?code", nil, ""); !strings.Contains(page, "Type the page code") || len(r.codes) != codes+1 {
		t.Errorf("the page for the code: %s, %q", page, r.codes)
	}
	if resp, _ := r.do("POST", "/auth", own, "code="+url.QueryEscape(r.codes[codes])); resp.StatusCode != 200 {
		t.Errorf("the page code: %d", resp.StatusCode)
	}
	for _, f := range []string{"break.html", "opened.html", "code.html"} {
		b, _ := Assets().Open(f)
		s, _ := io.ReadAll(b)
		if strings.Contains(strings.ToLower(string(s)), "terminal") {
			t.Errorf("%s speaks of a terminal", f)
		}
	}
}

// Elsewhere there is no such button, and the code comes as before.
func TestNoOpenAgainElsewhere(t *testing.T) {
	r := newRig(t)
	if resp, _ := r.do("POST", "/reopen", map[string]string{"Origin": r.base}, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("reopen: %d", resp.StatusCode)
	}
	if _, page := r.do("GET", "/login", nil, ""); !strings.Contains(page, "Page code from the terminal") {
		t.Errorf("the sign-in page: %s", page)
	}
}

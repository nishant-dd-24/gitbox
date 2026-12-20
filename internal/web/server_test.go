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

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	os.Chmod(dir, 0o700)
	r := &rig{t: t, clk: &clock{t: time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)}}
	var mu sync.Mutex
	s, err := Listen(Config{RuntimeDir: dir, Now: r.clk.now,
		NewCode: func(_, code string) { mu.Lock(); r.codes = append(r.codes, code); mu.Unlock() },
		API: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			r.api = append(r.api, req.Method+" "+req.URL.Path)
			io.WriteString(w, "api")
		})})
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
	fi, err := os.Stat(r.s.LaunchPath())
	if err != nil {
		r.t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		r.t.Errorf("launch file mode %v", fi.Mode().Perm())
	}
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
	if len(r.codes) != 1 || !regexp.MustCompile(`^[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}$`).MatchString(r.codes[0]) {
		t.Errorf("codes %q", r.codes)
	}
}

func TestEverythingNeedsTheSignIn(t *testing.T) {
	r := newRig(t)
	resp, _ := r.do("GET", "/", nil, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("/ without a cookie: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, p := range []string{"/api/session", "/api/status", "/index.html", "/app.js"} {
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
	// Typed in lower case, without the dash: still the code.
	resp, _ := r.do("POST", "/auth", own, "code="+url.QueryEscape(strings.ToLower(strings.ReplaceAll(code, "-", ""))))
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
	if resp, _ := r.do("POST", "/auth", own, "code="+code); resp.StatusCode != http.StatusForbidden {
		t.Errorf("the code still worked after %d wrong ones", codeTries)
	}
	// Opening the sign-in page prints a new code, at most once a minute.
	r.do("GET", "/login", nil, "")
	r.do("GET", "/login", nil, "")
	if len(r.codes) != 2 {
		t.Fatalf("codes after reopening: %q", r.codes)
	}
	if resp, _ := r.do("POST", "/auth", own, "code="+r.codes[1]); resp.StatusCode != 200 {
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
		if resp, _ := r.do("POST", "/auth", hdr, "code="+code); resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
			t.Errorf("%s: the right code %d", name, resp.StatusCode)
		}
	}
	// The sign-in page lets the browser name it as the origin.
	if resp, _ := r.do("GET", "/login", nil, ""); resp.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("sign-in page: Referrer-Policy %q", resp.Header.Get("Referrer-Policy"))
	}
	if resp, _ := r.do("POST", "/auth", map[string]string{"Origin": r.base, "Sec-Fetch-Site": "same-origin"}, "code="+code); resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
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

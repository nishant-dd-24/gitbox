package broker

import (
	"bytes"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/logx"
)

const token = "ghu_brokertestTOKEN0123456789abcdef"

type seen struct {
	Method, URL, Auth, UA, Proto, CT, Cookie string
	Body                                     string
}

type harness struct {
	t      *testing.T
	b      *Broker
	client *http.Client
	base   string // broker URL as the sandbox sees it
	mu     sync.Mutex
	got    []seen
	reply  func(w http.ResponseWriter, r *http.Request)
	log    *bytes.Buffer
}

func newHarness(t *testing.T, withToken bool, opts ...func(*Broker)) *harness {
	h := &harness{t: t, log: &bytes.Buffer{}}
	h.reply = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.Header().Set("Set-Cookie", "logged_in=yes")
		io.WriteString(w, "001e# service=git-upload-pack\n0000")
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.got = append(h.got, seen{r.Method, r.URL.String(), r.Header.Get("Authorization"), r.Header.Get("User-Agent"),
			r.Header.Get("Git-Protocol"), r.Header.Get("Content-Type"), r.Header.Get("Cookie"), string(body)})
		h.mu.Unlock()
		h.reply(w, r)
	}))
	t.Cleanup(up.Close)
	tr, err := auth.NewTransport("")
	if err != nil {
		t.Fatal(err)
	}
	h.b = &Broker{Owner: "Octo", Repo: "hello", Upstream: up.URL, Transport: tr, Log: logx.New(h.log, logx.LevelDebug)}
	if withToken {
		s, err := auth.NewSecret([]byte(token))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Wipe() })
		h.b.Token = s
	}
	for _, o := range opts {
		o(h.b)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go h.b.Serve(l)
	t.Cleanup(func() { h.b.Close() })
	h.base = "http://" + l.Addr().String()
	h.client = &http.Client{CheckRedirect: auth.NoRedirect}
	return h
}

func (h *harness) do(method, path string, hdr map[string]string, body string) (*http.Response, string) {
	h.t.Helper()
	req, err := http.NewRequest(method, h.base+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func wantAuth() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

func TestBrokerForwardsFetchWithCredential(t *testing.T) {
	h := newHarness(t, true)
	resp, body := h.do("GET", "/octo/hello.git/info/refs?service=git-upload-pack",
		map[string]string{"User-Agent": "git/2.43.0", "Git-Protocol": "version=2", "Authorization": "Basic c2FuZGJveDpzZWNyZXQ=", "Cookie": "a=b"}, "")
	if resp.StatusCode != 200 || !strings.HasPrefix(body, "001e# service") {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Set-Cookie") != "" || resp.Header.Get("Content-Type") != "application/x-git-upload-pack-advertisement" {
		t.Fatalf("response headers %v", resp.Header)
	}
	g := h.got[0]
	if g.Method != "GET" || g.URL != "/Octo/hello.git/info/refs?service=git-upload-pack" {
		t.Errorf("upstream request %+v", g)
	}
	if g.Auth != wantAuth() {
		t.Errorf("upstream Authorization %q: the sandbox's header must be replaced by the session credential", g.Auth)
	}
	if g.UA != "git/2.43.0" || g.Proto != "version=2" || g.Cookie != "" {
		t.Errorf("forwarded headers %+v", g)
	}
	if strings.Contains(body, token) || strings.Contains(h.log.String(), token) {
		t.Fatal("token leaked to the sandbox or the log")
	}

	h.advertise(map[string]string{"refs/heads/main": oidA})
	h.reply = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		io.WriteString(w, "0000")
	}
	push := pushBody([]Command{{oidA, oidB, "refs/heads/main"}}, "report-status") + "PACKDATA"
	resp, _ = h.do("POST", "/octo/hello.git/git-receive-pack",
		map[string]string{"Content-Type": "application/x-git-receive-pack-request", "User-Agent": "curl/8"}, push)
	if resp.StatusCode != 200 {
		t.Fatalf("push status %d", resp.StatusCode)
	}
	g = h.got[2]
	if g.URL != "/Octo/hello.git/git-receive-pack" || g.Body != push || g.UA != "git/gitbox" || g.CT != "application/x-git-receive-pack-request" {
		t.Errorf("push forwarded as %+v", g)
	}
}

func TestBrokerRefusals(t *testing.T) {
	h := newHarness(t, true)
	upload := map[string]string{"Content-Type": "application/x-git-upload-pack-request"}
	for _, c := range []struct {
		name, method, path string
		hdr                map[string]string
	}{
		{"other repo", "GET", "/octo/other.git/info/refs?service=git-upload-pack", nil},
		{"other owner", "GET", "/evil/hello.git/info/refs?service=git-upload-pack", nil},
		{"no .git", "GET", "/octo/hello/info/refs?service=git-upload-pack", nil},
		{"dumb protocol", "GET", "/octo/hello.git/info/refs", nil},
		{"objects", "GET", "/octo/hello.git/objects/info/packs", nil},
		{"bad service", "GET", "/octo/hello.git/info/refs?service=git-upload-archive", nil},
		{"extra query", "GET", "/octo/hello.git/info/refs?service=git-upload-pack&x=1", nil},
		{"encoded traversal", "GET", "/octo/hello.git/..%2f..%2fapi/info/refs?service=git-upload-pack", nil},
		{"double slash", "GET", "/octo//hello.git/info/refs?service=git-upload-pack", nil},
		{"api", "GET", "/api/v3/user", nil},
		{"put", "PUT", "/octo/hello.git/git-upload-pack", upload},
		{"wrong content type", "POST", "/octo/hello.git/git-upload-pack", map[string]string{"Content-Type": "text/plain"}},
		{"bad encoding", "POST", "/octo/hello.git/git-upload-pack", map[string]string{"Content-Type": "application/x-git-upload-pack-request", "Content-Encoding": "br"}},
		{"post with query", "POST", "/octo/hello.git/git-upload-pack?x", upload},
	} {
		resp, body := h.do(c.method, c.path, c.hdr, "")
		if resp.StatusCode != http.StatusForbidden || !strings.HasPrefix(body, "gitbox: ") {
			t.Errorf("%s: status %d body %q", c.name, resp.StatusCode, body)
		}
	}
	if len(h.got) != 0 {
		t.Fatalf("refused requests reached GitHub: %+v", h.got)
	}
}

func TestBrokerUpstreamAnswers(t *testing.T) {
	h := newHarness(t, false)
	h.reply = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		w.WriteHeader(http.StatusUnauthorized)
	}
	resp, body := h.do("GET", "/octo/hello.git/info/refs?service=git-upload-pack", nil, "")
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" || !strings.Contains(body, "no GitHub sign-in") {
		t.Fatalf("401 passed on: %d %v %q", resp.StatusCode, resp.Header, body)
	}
	if h.got[0].Auth != "" {
		t.Fatal("anonymous broker sent credentials")
	}
	resp, body = h.do("GET", "/octo/hello.git/info/refs?service=git-receive-pack", nil, "")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "pushing needs GitHub sign-in") || len(h.got) != 1 {
		t.Fatalf("anonymous push: %d %q", resp.StatusCode, body)
	}
	h.reply = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/", http.StatusFound)
	}
	if resp, _ := h.do("GET", "/octo/hello.git/info/refs?service=git-upload-pack", nil, ""); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("redirect: %d", resp.StatusCode)
	}
}

// GitHub knows the credential no more, or knows it and shows it nothing.
func TestBrokerSignInEnded(t *testing.T) {
	h := newHarness(t, true)
	ended := 0
	h.b.Ended = func() { ended++ }
	for _, c := range []struct {
		status, ended int
		says          string
	}{{http.StatusUnauthorized, 1, "no longer accepts this session's sign-in"}, {http.StatusNotFound, 0, "refused access to Octo/hello"},
		{http.StatusForbidden, 0, "refused access to Octo/hello"}} {
		ended = 0
		h.reply = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			w.WriteHeader(c.status)
		}
		resp, body := h.do("GET", "/octo/hello.git/info/refs?service=git-receive-pack", nil, "")
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != "" || !strings.Contains(body, c.says) || ended != c.ended {
			t.Errorf("%d: %d %v %q, ended %d times", c.status, resp.StatusCode, resp.Header, body, ended)
		}
	}
}

func TestBrokerWipedToken(t *testing.T) {
	h := newHarness(t, true)
	h.b.Token.Wipe()
	resp, body := h.do("GET", "/octo/hello.git/info/refs?service=git-upload-pack", nil, "")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "wiped") || len(h.got) != 0 {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
}

func TestBrokerCheck(t *testing.T) {
	tr, _ := auth.NewTransport("")
	log := logx.New(io.Discard, logx.LevelInfo)
	for _, up := range []string{"http://github.com", "ftp://x", "https://github.com/path", "https://u:p@github.com", ""} {
		b := &Broker{Owner: "o", Repo: "r", Upstream: up, Transport: tr, Log: log}
		if b.Check() == nil {
			t.Errorf("upstream %q accepted", up)
		}
	}
	b := &Broker{Owner: "o", Repo: "r", Upstream: "https://github.com", Transport: tr, Log: log}
	if err := b.Check(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	b.Close()
}

// PLAN 7.3: past the burst, requests are refused with 429 and never
// reach GitHub, so a loop in the sandbox cannot spend the user's limit.
func TestBrokerRateLimit(t *testing.T) {
	h := newHarness(t, true, func(b *Broker) { b.Rate, b.Burst = 0.001, 3 })
	path := "/octo/hello.git/info/refs?service=git-upload-pack"
	for i := 0; i < 3; i++ {
		if resp, body := h.do("GET", path, nil, ""); resp.StatusCode != 200 {
			t.Fatalf("request %d within the burst: %d %q", i, resp.StatusCode, body)
		}
	}
	resp, body := h.do("GET", path, nil, "")
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !strings.Contains(body, "too many Git requests") {
		t.Fatalf("past the burst: %d %v %q", resp.StatusCode, resp.Header, body)
	}
	if n := len(h.got); n != 3 {
		t.Fatalf("%d requests reached upstream, want 3", n)
	}
}

// PLAN 7.4: parse accepts exactly the four smart-HTTP requests for the
// authorised repository, whatever path, query, method and headers the
// sandbox sends.
func FuzzParseRoute(f *testing.F) {
	for _, s := range []string{
		"/octo/hello.git/info/refs?service=git-upload-pack",
		"/Octo/Hello.git/info/refs?service=git-receive-pack",
		"/octo/hello.git/git-upload-pack",
		"/octo/hello.git/../other.git/git-upload-pack",
		"/octo/hello.git/info/refs?service=git-upload-pack&x=1",
		"/octo/hello.git//git-upload-pack",
		"/octo/hello%2egit/git-upload-pack",
	} {
		f.Add("GET", s, "")
		f.Add("POST", s, "application/x-git-upload-pack-request")
	}
	b := &Broker{Owner: "Octo", Repo: "hello"}
	f.Fuzz(func(t *testing.T, method, target, ct string) {
		r, err := http.NewRequest(method, "http://broker"+target, nil)
		if err != nil {
			return
		}
		r.Header.Set("Content-Type", ct)
		rt, why := b.parse(r)
		if why != "" {
			return
		}
		method = r.Method // NewRequest turns "" into GET
		p := r.URL.EscapedPath()
		parts := strings.Split(p, "/")
		if len(parts) != 4 && len(parts) != 5 || parts[0] != "" ||
			!strings.EqualFold(parts[1], "octo") || !strings.EqualFold(parts[2], "hello.git") {
			t.Fatalf("accepted %s %q", method, target)
		}
		switch {
		case rt.advert:
			if method != "GET" || strings.Join(parts[3:], "/") != "info/refs" || r.URL.RawQuery != "service="+rt.service {
				t.Fatalf("accepted advert %s %q", method, target)
			}
		default:
			if method != "POST" || len(parts) != 4 || parts[3] != rt.service || r.URL.RawQuery != "" || ct != "application/x-"+rt.service+"-request" {
				t.Fatalf("accepted %s %q (%q)", method, target, ct)
			}
		}
		if rt.service != "git-upload-pack" && rt.service != "git-receive-pack" {
			t.Fatalf("service %q", rt.service)
		}
	})
}

type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) { panic("transport blew up") }

// PLAN 9.2: a handler that panics is reported once to OnFailure, which
// ends the session; net/http alone would log it and keep serving.
func TestBrokerFailureReported(t *testing.T) {
	got := make(chan error, 4)
	h := newHarness(t, true, func(b *Broker) {
		b.Transport = panicTransport{}
		b.OnFailure = func(err error) { got <- err }
	})
	for i := 0; i < 2; i++ {
		if resp, err := h.client.Get(h.base + "/octo/hello.git/info/refs?service=git-upload-pack"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				t.Fatal("request succeeded")
			}
		}
	}
	select {
	case err := <-got:
		if !strings.Contains(err.Error(), "internal error: transport blew up") {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnFailure not called")
	}
	h.b.Close()
	select {
	case err := <-got:
		t.Fatalf("reported twice: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// A listener that fails is a failure; Close is not.
func TestBrokerServeErrorReported(t *testing.T) {
	got := make(chan error, 1)
	b := &Broker{Owner: "o", Repo: "r", Upstream: "https://github.com", Transport: http.DefaultTransport, Log: logx.New(io.Discard, logx.LevelError),
		OnFailure: func(err error) { got <- err }}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- b.Serve(l) }()
	time.Sleep(50 * time.Millisecond)
	l.Close()
	if err := <-done; err == nil {
		t.Fatal("Serve returned nil for a broken listener")
	}
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("OnFailure not called")
	}
	b2 := &Broker{Owner: "o", Repo: "r", Upstream: "https://github.com", Transport: http.DefaultTransport, Log: logx.New(io.Discard, logx.LevelError),
		OnFailure: func(err error) { t.Errorf("Close reported as failure: %v", err) }}
	l2, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() { done <- b2.Serve(l2) }()
	time.Sleep(50 * time.Millisecond)
	b2.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

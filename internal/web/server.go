package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// The server (PLAN 16.1, 16.1a; D-032, D-049, D-068). It listens only on
// 127.0.0.1, lets in only the person who can read the launch file or the
// terminal, and refuses everything else before any handler runs.

const (
	// TokenTTL is how long the launch token and the short code last.
	TokenTTL = 5 * time.Minute
	// DefaultIdle ends a UI session nobody has used for this long.
	DefaultIdle = 30 * time.Minute
	// codeTries is how many wrong short codes end the current one.
	codeTries  = 5
	csrfHeader = "X-Gitbox-CSRF"
)

// The short code's alphabet leaves out letters and digits that look alike.
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// Config sets up a Server.
type Config struct {
	// Port is 0 for a free port chosen by the kernel; any other port is
	// used as given or the server does not start (D-032).
	Port int
	// RuntimeDir is the session's private directory, where launch.html
	// is written (0600).
	RuntimeDir string
	// Idle ends the UI session when no request came for this long
	// (DefaultIdle when 0).
	Idle time.Duration
	// SinceInput, when set, is how long nobody has touched this PC, in any
	// program: the session lasts while somebody does, as a student works in
	// Visual Studio and not on the page (Managed Mode; D-087 c).
	SinceInput func() (time.Duration, error)
	// Reopen, when set, opens the launch file in the user's browser. The
	// sign-in page then has a button for it in place of the code, which
	// nobody sees unless no browser opens (Managed Mode; D-087 c).
	Reopen func(launchPath string) error
	// NewCode is told the launch file and the short code each time a
	// new pair is made: at start, and when the sign-in page is opened
	// after the last pair was used, expired or ended by wrong codes (at
	// most once a minute, so the terminal shows each one).
	NewCode func(launchPath, shortCode string)
	// API serves /api/; requests reach it only after every check. SetAPI
	// puts another one in its place.
	API http.Handler
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

// Server is the running web UI.
type Server struct {
	cfg  Config
	ln   net.Listener
	port int
	host string
	srv  *http.Server

	mu         sync.Mutex
	api        http.Handler
	token      string // the launch token, "" once spent
	code       string // the short code, "" once spent
	codeFails  int
	issued     time.Time
	reissued   time.Time
	reopened   time.Time
	cookieName string
	cookie     string // the UI session's secret, "" when none
	csrf       string
	lastSeen   time.Time
	// endSession ends the signed-in browser session's context: open
	// event streams close when it is replaced, idles out or the server
	// stops.
	sessCtx    context.Context
	endSession context.CancelFunc
	stop       chan struct{}
}

// ErrPortInUse is returned when a fixed port cannot be had.
var ErrPortInUse = errors.New("the port is in use")

// Listen binds 127.0.0.1 and writes the launch file; Serve starts
// answering.
func Listen(cfg Config) (*Server, error) {
	if cfg.Idle == 0 {
		cfg.Idle = DefaultIdle
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return nil, fmt.Errorf("port %d is not a port", cfg.Port)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		if cfg.Port != 0 && portInUse(err) {
			return nil, fmt.Errorf("127.0.0.1:%d: %w; no other port is tried", cfg.Port, ErrPortInUse)
		}
		return nil, err
	}
	s := &Server{cfg: cfg, api: cfg.API, ln: ln, port: ln.Addr().(*net.TCPAddr).Port, stop: make(chan struct{})}
	s.sessCtx, s.endSession = context.WithCancel(context.Background())
	s.endSession()
	s.host = "127.0.0.1:" + strconv.Itoa(s.port)
	s.cookieName = "gitbox-" + strconv.Itoa(s.port) + "-" + secret(4)
	if err := s.issue(true); err != nil {
		ln.Close()
		return nil, err
	}
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		// The standard library's own messages name no request data, but
		// nothing here reaches a log the user did not ask for.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return s, nil
}

// SetAPI has another handler serve /api/ from now on: a project's takes the
// place of Home's. The sign-in to the page stays; what the first one handed
// out, a review above all, means nothing to the second.
func (s *Server) SetAPI(h http.Handler) {
	s.mu.Lock()
	s.api = h
	s.mu.Unlock()
}

func (s *Server) handler() http.Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.api
}

// Port is the port the server listens on.
func (s *Server) Port() int { return s.port }

// LaunchPath is where the launch file is.
func (s *Server) LaunchPath() string { return filepath.Join(s.cfg.RuntimeDir, "launch.html") }

// Serve answers until Close.
func (s *Server) Serve() error {
	go s.watchIdle()
	err := s.srv.Serve(s.ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close stops listening, ends the UI session and removes the launch file.
func (s *Server) Close() error {
	s.mu.Lock()
	s.token, s.code, s.cookie = "", "", ""
	s.endSession()
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	s.mu.Unlock()
	os.Remove(s.LaunchPath())
	// Let answers already written reach the page (the end request's own
	// answer above all), then cut whatever is still open.
	ctx, cancel := context.WithTimeout(context.Background(), closeGrace)
	defer cancel()
	if err := s.srv.Shutdown(ctx); err == nil {
		return nil
	}
	return s.srv.Close()
}

// closeGrace is how long Close waits for open requests to finish.
const closeGrace = 2 * time.Second

// secret is n random bytes as hex.
func secret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on Linux
	}
	return hex.EncodeToString(b)
}

// shortCode is the page code, in three groups of three. GitHub's, which a
// student types on the phone at about the same time, is ABCD-1234 (UX-17).
func shortCode() string {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		// 256 is not a multiple of the alphabet's 31, so reject the top.
		for b[i] >= 248 {
			var c [1]byte
			if _, err := rand.Read(c[:]); err != nil {
				panic(err)
			}
			b[i] = c[0]
		}
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b[:3]) + " " + string(b[3:6]) + " " + string(b[6:])
}

// typedCode is a code as shortCode writes it, however it was typed.
func typedCode(s string) string {
	s = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(s)))
	if len(s) != 9 {
		return s
	}
	return s[:3] + " " + s[3:6] + " " + s[6:]
}

// issue makes a new launch token and short code and writes the launch
// file. tell passes the code on, to be shown. Callers hold no lock.
func (s *Server) issue(tell bool) error {
	tok, code := secret(32), shortCode()
	if err := writeLaunch(s.LaunchPath(), s.host, tok); err != nil {
		return err
	}
	s.mu.Lock()
	s.token, s.code, s.codeFails, s.issued = tok, code, 0, s.cfg.Now()
	s.mu.Unlock()
	if tell && s.cfg.NewCode != nil {
		s.cfg.NewCode(s.LaunchPath(), code)
	}
	return nil
}

// reopenEvery is how soon the browser may be opened again.
const reopenEvery = 3 * time.Second

// reopen opens the page again after a break: a new launch file, opened as at
// the start. Nothing secret goes through the page that asks, so whoever asks
// learns nothing; but only Gitbox's own page may, as each time a window
// opens.
func (s *Server) reopen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.sameOrigin(r) || fromOtherSite(r) {
		plain(w, http.StatusForbidden, "This request did not come from Gitbox's own page.")
		return
	}
	s.mu.Lock()
	now := s.cfg.Now()
	soon := !s.reopened.IsZero() && now.Sub(s.reopened) < reopenEvery
	if !soon {
		s.reopened = now
	}
	s.mu.Unlock()
	to := "/login?opened"
	if !soon {
		err := s.issue(false)
		if err == nil {
			err = s.cfg.Reopen(s.LaunchPath())
		}
		if err != nil {
			s.mu.Lock()
			code := s.code
			s.reissued = now
			s.mu.Unlock()
			if s.cfg.NewCode != nil && code != "" {
				s.cfg.NewCode(s.LaunchPath(), code)
			}
			to = "/login?code"
		}
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// writeLaunch writes the page that signs the browser in. The token is
// in the file (0600, in a 0700 directory; on Windows with the same
// meaning in its access list), never in a URL or on a
// command line (D-068).
func writeLaunch(path, host, token string) error {
	page := `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Opening Gitbox</title>
<meta name="referrer" content="no-referrer"></head>
<body><form id="f" method="post" action="http://` + host + `/auth">
<input type="hidden" name="t" value="` + html.EscapeString(token) + `">
<p>Opening Gitbox… If nothing happens, <button type="submit">Open Gitbox</button></p>
</form><script>document.getElementById("f").submit()</script></body></html>
`
	tmp := path + ".tmp"
	f, err := fsafe.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(page)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return fsafe.Replace(tmp, path)
}

// spend forgets the token and code and removes the launch file.
func (s *Server) spend() {
	s.token, s.code = "", ""
	os.Remove(s.LaunchPath())
}

// Entered is whether somebody came in with the way in that was made last.
func (s *Server) Entered() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token == ""
}

func eq(a, b string) bool {
	return a != "" && len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
}

func plain(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	io.WriteString(w, msg+"\n")
}

// ServeHTTP runs every check, in order, before any page or API answer.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.headers(w)
	// DNS rebinding: only the exact address this server has.
	if r.Host != s.host {
		plain(w, http.StatusMisdirectedRequest, "Gitbox answers only at http://"+s.host+"/.")
		return
	}
	switch r.URL.Path {
	case "/auth":
		s.auth(w, r)
		return
	case "/login":
		s.login(w, r)
		return
	case "/reopen":
		if s.cfg.Reopen != nil {
			s.reopen(w, r)
			return
		}
	case "/fonts.css", "/tokens.css", "/login.css", "/icon.svg":
		// What the sign-in page needs; it says nothing about the work.
		s.asset(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/fonts/") {
		s.asset(w, r)
		return
	}
	if !s.signedIn(r) {
		if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !s.sameOrigin(r) || !s.csrfOK(r) {
			plain(w, http.StatusForbidden, "This request did not come from Gitbox's own page.")
			return
		}
	} else if fromOtherSite(r) {
		// A read the browser says another site started.
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if r.URL.Path == "/api/session" {
			s.session(w, r)
			return
		}
		api := s.handler()
		if api == nil {
			http.NotFound(w, r)
			return
		}
		// What the API does for this request ends with the session.
		s.mu.Lock()
		sess := s.sessCtx
		s.mu.Unlock()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(sess, cancel)()
		api.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	s.asset(w, r)
}

// fromOtherSite is whether the browser says another site made this
// request. Old browsers and other programs say nothing.
func fromOtherSite(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site != "" && site != "same-origin" && site != "none"
}

func (s *Server) sameOrigin(r *http.Request) bool {
	return r.Header.Get("Origin") == "http://"+s.host
}

func (s *Server) csrfOK(r *http.Request) bool {
	s.mu.Lock()
	c := s.csrf
	s.mu.Unlock()
	return eq(r.Header.Get(csrfHeader), c)
}

// signedIn checks the cookie and the idle time, and counts the request
// as use.
func (s *Server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !eq(c.Value, s.cookie) {
		return false
	}
	if s.idleLocked() {
		s.signOutLocked()
		return false
	}
	s.lastSeen = s.cfg.Now()
	return true
}

// idleLocked is whether nobody has used the page for the idle time, nor,
// where that counts, this PC.
func (s *Server) idleLocked() bool {
	now := s.cfg.Now()
	if now.Sub(s.lastSeen) <= s.cfg.Idle {
		return false
	}
	if s.cfg.SinceInput != nil {
		if since, err := s.cfg.SinceInput(); err == nil && since <= s.cfg.Idle {
			s.lastSeen = now.Add(-since)
			return false
		}
	}
	return true
}

func (s *Server) signOutLocked() {
	s.cookie, s.csrf = "", ""
	s.endSession()
}

// watchIdle ends a session nobody used for the idle time even while a
// page keeps an event stream open, which is not use.
func (s *Server) watchIdle() {
	t := time.NewTicker(min(s.cfg.Idle/4, 15*time.Second))
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.mu.Lock()
			if s.cookie != "" && s.idleLocked() {
				s.signOutLocked()
			}
			s.mu.Unlock()
		}
	}
}

// auth takes the launch token or the short code, once.
func (s *Server) auth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		plain(w, http.StatusMethodNotAllowed, "Open Gitbox with the launch file or the code it printed.")
		return
	}
	// The launch file posts from file://, whose Origin is "null"; the
	// code form posts from the sign-in page. Any other site is refused.
	if o := r.Header.Get("Origin"); o != "" && o != "null" && o != "http://"+s.host {
		plain(w, http.StatusForbidden, "This sign-in did not come from Gitbox.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil {
		plain(w, http.StatusBadRequest, "The sign-in could not be read.")
		return
	}
	tok := r.PostForm.Get("t")
	code := typedCode(r.PostForm.Get("code"))
	// Only the launch file has a reason to post from a "null" origin, and
	// it holds the token. A code from one, or one the browser says another
	// site sent, is a page guessing or using up the tries: it is refused
	// without counting, so it cannot lock the user out.
	if tok == "" && (r.Header.Get("Origin") == "null" || fromOtherSite(r)) {
		plain(w, http.StatusForbidden, "This sign-in did not come from Gitbox. Open http://"+s.host+"/ and type the code there.")
		return
	}
	s.mu.Lock()
	now := s.cfg.Now()
	expired := now.Sub(s.issued) > TokenTTL
	ok := !expired && (eq(tok, s.token) || (tok == "" && eq(code, s.code)))
	if !ok && tok == "" && code != "" && s.code != "" {
		s.codeFails++
		if s.codeFails >= codeTries {
			s.spend()
		}
	}
	if !ok {
		s.mu.Unlock()
		msg := "That sign-in is not valid: it was already used, it expired, or it is wrong. Run gitbox ui --web again for a new one."
		if code != "" {
			msg = "That page code is not valid: it was already used, it expired, or it is wrong. Check the code Gitbox printed and try again; after 5 wrong codes, run gitbox ui --web again."
		}
		if s.cfg.Reopen != nil {
			msg = "This way in was already used, or it is more than five minutes old. Open http://" + s.host + "/ for another one. Your files are as they were."
		}
		plain(w, http.StatusForbidden, msg)
		return
	}
	s.spend()
	s.endSession() // a new sign-in replaces any earlier browser session
	s.sessCtx, s.endSession = context.WithCancel(context.Background())
	s.cookie, s.csrf, s.lastSeen = secret(32), secret(32), now
	val := s.cookie
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: s.cookieName, Value: val, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	// A redirect would carry on the launch file's cross-site navigation,
	// and a SameSite=Strict cookie is not sent on that; this page moves
	// to / from Gitbox's own origin instead (D-068).
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=/"><link rel="icon" type="image/svg+xml" href="/icon.svg"><title>Gitbox</title></head><body><p><a href="/">Open Gitbox</a></p></body></html>`)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	page := "login.html"
	if s.cfg.Reopen != nil {
		if s.signedIn(r) { // opened again in another tab
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		q := r.URL.Query()
		page = "break.html"
		if q.Has("opened") {
			page = "opened.html"
		}
		if !q.Has("code") {
			w.Header().Set("Referrer-Policy", "same-origin")
			s.serve(w, page)
			return
		}
		page = "code.html"
	}
	s.mu.Lock()
	now := s.cfg.Now()
	stale := s.code == "" || now.Sub(s.issued) > TokenTTL
	again := stale && now.Sub(s.reissued) >= time.Minute
	if again {
		s.reissued = now
	}
	s.mu.Unlock()
	// With no-referrer the browser would send the form with Origin
	// "null", as any sandboxed page can; this way it names this page.
	w.Header().Set("Referrer-Policy", "same-origin")
	if again {
		// A new code goes to the terminal, which only the user sees.
		s.issue(true)
	}
	s.serve(w, page)
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	c := s.csrf
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"csrf":%q}`, c)
}

// asset serves the embedded page; nothing else is ever served.
func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	if strings.HasPrefix(p, "fonts/LICENSE") {
		p = "fonts/LICENSE.txt"
	}
	if !fs.ValidPath(p) || !s.serve(w, p) {
		http.NotFound(w, r)
	}
}

// theme is "light" or "dark" where the user chose one, else "".
func (s *Server) theme() string {
	a, ok := s.handler().(interface{ Theme() string })
	if !ok {
		return ""
	}
	if t := a.Theme(); t == "light" || t == "dark" {
		return t
	}
	return ""
}

// serve writes one file of the page's; false is none of that name.
func (s *Server) serve(w http.ResponseWriter, name string) bool {
	b, err := fs.ReadFile(Assets(), name)
	if err != nil {
		return false
	}
	if t := s.theme(); t != "" && strings.HasSuffix(name, ".html") {
		// In the page as it is sent, so that nothing flashes (W-12).
		b = bytes.Replace(b, []byte(`<html lang="en">`), []byte(`<html lang="en" data-theme="`+t+`">`), 1)
	}
	w.Header().Set("Content-Type", contentType(name))
	w.Write(b)
	return true
}

func contentType(p string) string {
	switch filepath.Ext(p) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".svg":
		return "image/svg+xml"
	}
	return "text/plain; charset=utf-8"
}

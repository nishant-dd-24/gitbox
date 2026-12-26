// Package couriertest is a GitHub for tests: the device sign-in, the few
// questions that Gitbox asks about it, and repositories that Git's own
// server program serves. Only tests import it.
package couriertest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
)

// Token has the form of a GitHub App's. It opens nothing.
const Token = "ghu_TESTtestTESTtest0123456789"

// Hub is the GitHub. The repository OWNER/REPO is the bare one in
// Root\OWNER\REPO.git.
type Hub struct {
	Root string
	srv  *httptest.Server

	mu       sync.Mutex
	private  bool   // only shown to who is signed in
	revoked  bool   // the token is not accepted any more
	answer   string // to the token request, instead of the token
	readOnly bool   // it takes no upload
	noName   bool   // the account has only a login
	reaches  []string
	empty    map[string]bool // those of them without files
	all      bool            // the app may open all of the account's own
	signIns  int
	requests []string
	before   func(r *http.Request) // runs before each request of Git's
	at       map[string]string     // OWNER/REPO -> another bare repository
}

// Serve has repo be the bare repository in dir.
func (h *Hub) Serve(repo, dir string) { h.mu.Lock(); h.at[repo] = dir; h.mu.Unlock() }

// New starts a hub whose repositories are served by the Git of gitExe. It
// skips the test if that has no server program, as Visual Studio's has not.
func New(t testing.TB, gitExe string) *Hub {
	t.Helper()
	out, err := exec.Command(gitExe, "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(filepath.FromSlash(strings.TrimSpace(string(out))), "git-http-backend")
	if runtime.GOOS == "windows" {
		backend += ".exe"
	}
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("this Git cannot serve a repository: %v", err)
	}
	h := &Hub{Root: t.TempDir(), at: map[string]string{}}
	serve := func(w http.ResponseWriter, r *http.Request) {
		root := h.Root
		h.mu.Lock()
		for repo, dir := range h.at {
			if rest, ok := strings.CutPrefix(r.URL.Path, "/"+repo+".git/"); ok {
				root, r.URL.Path = filepath.Dir(dir), "/"+filepath.Base(dir)+"/"+rest
			}
		}
		h.mu.Unlock()
		(&cgi.Handler{Path: backend, Dir: root, Stderr: io.Discard,
			Env: []string{"GIT_PROJECT_ROOT=" + filepath.ToSlash(root), "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=test", "GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_GLOBAL=" + filepath.Join(h.Root, "none"), "HOME=" + h.Root},
			InheritEnv: []string{"SystemRoot", "PATH", "TEMP", "TMP"}}).ServeHTTP(w, r)
	}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.serve(http.HandlerFunc(serve), w, r) }))
	t.Cleanup(h.srv.Close)
	return h
}

// Private says whether the repositories are shown without a sign-in.
func (h *Hub) Private(yes bool) { h.mu.Lock(); h.private = yes; h.mu.Unlock() }

// Answer sets what GitHub says once the code was shown, such as
// {"error":"access_denied"}; "" is the token.
func (h *Hub) Answer(json string) { h.mu.Lock(); h.answer = json; h.mu.Unlock() }

// ReadOnly has GitHub refuse every upload, as it does to an account that may
// only read.
func (h *Hub) ReadOnly(yes bool) { h.mu.Lock(); h.readOnly = yes; h.mu.Unlock() }

// Reaches has the app be allowed for these repositories, OWNER/REPO.
func (h *Hub) Reaches(repos ...string) { h.mu.Lock(); h.reaches = repos; h.mu.Unlock() }

// Empty has GitHub say that these repositories have no files yet.
func (h *Hub) Empty(repos ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.empty = map[string]bool{}
	for _, r := range repos {
		h.empty[r] = true
	}
}

// AllowsAll has the app be allowed for all of the account's repositories.
func (h *Hub) AllowsAll(yes bool) { h.mu.Lock(); h.all = yes; h.mu.Unlock() }

// NoName has the account's owner give GitHub no name.
func (h *Hub) NoName(yes bool) { h.mu.Lock(); h.noName = yes; h.mu.Unlock() }

// Before has f run before each request of Git's.
func (h *Hub) Before(f func(r *http.Request)) { h.mu.Lock(); h.before = f; h.mu.Unlock() }

// SignIns is how often somebody signed in.
func (h *Hub) SignIns() int { h.mu.Lock(); defer h.mu.Unlock(); return h.signIns }

// Revoked is whether Gitbox had the sign-in taken back.
func (h *Hub) Revoked() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.revoked }

// EndSignIn is what a session on another computer does when it ends: GitHub
// revokes all of the user's sign-ins to the app.
func (h *Hub) EndSignIn() { h.mu.Lock(); h.revoked = true; h.mu.Unlock() }

// Requests are the paths asked for so far.
func (h *Hub) Requests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.requests...)
}

// Close ends the hub, as if the network were gone.
func (h *Hub) Close() { h.srv.Close() }

func (h *Hub) serve(git http.Handler, w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.requests = append(h.requests, r.Method+" "+r.URL.RequestURI())
	private, revoked, answer, before, readOnly, reaches := h.private, h.revoked, h.answer, h.before, h.readOnly, h.reaches
	empty, noName, selection := h.empty, h.noName, "selected"
	if h.all {
		selection = "all"
	}
	h.mu.Unlock()
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+Token))
	a := r.Header.Get("Authorization")
	signedIn := (a == basic || a == "Bearer "+Token) && !revoked
	if a != "" && !signedIn {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.URL.Path == "/login/device/code":
		io.WriteString(w, `{"device_code":"dev-1","user_code":"WDJB-MJHT","verification_uri":"`+h.srv.URL+`/login/device","expires_in":900,"interval":1}`)
	case r.URL.Path == "/login/oauth/access_token":
		if answer == "" {
			h.mu.Lock()
			h.signIns, h.revoked = h.signIns+1, false
			h.mu.Unlock()
			answer = `{"access_token":"` + Token + `","token_type":"bearer","scope":"","expires_in":28800}`
		}
		io.WriteString(w, answer)
	case strings.HasPrefix(r.URL.Path, "/repos/") && signedIn:
		repo := strings.TrimPrefix(r.URL.Path, "/repos/")
		h.mu.Lock()
		dir := h.at[repo]
		h.mu.Unlock()
		if dir == "" {
			dir = filepath.Join(h.Root, filepath.FromSlash(repo)+".git")
		}
		if _, err := os.Stat(dir); err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": 42, "full_name": repo})
	case r.URL.Path == "/user" && signedIn:
		name := `"Asha Rao"`
		if noName {
			name = "null"
		}
		io.WriteString(w, `{"id":4711,"login":"octo-student","name":`+name+`}`)
	case r.URL.Path == "/user/installations" && signedIn:
		if len(reaches) == 0 {
			io.WriteString(w, `{"total_count":0,"installations":[]}`)
			return
		}
		io.WriteString(w, `{"total_count":1,"installations":[{"id":1,"repository_selection":"`+selection+`","account":{"id":4711}}]}`)
	case r.URL.Path == "/user/installations/1/repositories" && signedIn:
		type repo struct {
			ID   int    `json:"id"`
			Name string `json:"full_name"`
			Size int    `json:"size"`
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		out := struct {
			Total int    `json:"total_count"`
			Repos []repo `json:"repositories"`
		}{Total: len(reaches), Repos: []repo{}}
		for i := (page - 1) * 100; i < min(page*100, len(reaches)); i++ {
			size := 12
			if empty[reaches[i]] {
				size = 0
			}
			out.Repos = append(out.Repos, repo{i + 1, reaches[i], size})
		}
		json.NewEncoder(w).Encode(out)
	case readOnly && strings.Contains(r.URL.RequestURI(), "git-receive-pack"):
		w.WriteHeader(http.StatusForbidden)
	case r.URL.Path == "/credentials/revoke":
		h.mu.Lock()
		h.revoked = true
		h.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	case strings.Contains(r.URL.Path, ".git/") && (signedIn || !private):
		if before != nil {
			before(r)
		}
		if r.ContentLength < 0 { // CGI has no word for that
			f, err := os.CreateTemp(h.Root, "body")
			if err != nil {
				panic(err)
			}
			defer os.Remove(f.Name())
			defer f.Close()
			if r.ContentLength, err = io.Copy(f, r.Body); err != nil {
				return
			}
			f.Seek(0, io.SeekStart)
			r.Body, r.TransferEncoding = f, nil
		}
		git.ServeHTTP(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// Place is the hub as the courier knows it.
func (h *Hub) Place() courier.Place { return placeAt(h.srv.URL) }

func placeAt(url string) courier.Place {
	return courier.Place{
		Endpoints: auth.Endpoints{DeviceCode: url + "/login/device/code", AccessToken: url + "/login/oauth/access_token", API: url},
		Git:       url,
		Transport: func(string) (http.RoundTripper, error) { return auth.NewTransport("") },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case <-time.After(10 * time.Millisecond):
				return nil
			}
		},
	}
}

// URL is where the hub is, for StartAt in another process.
func (h *Hub) URL() string { return h.srv.URL }

// Start starts a courier for the hub in this process: a confined one does
// not reach servers on this PC.
func (h *Hub) Start() (*courier.Client, error) { return StartAt(h.srv.URL) }

// StartAt is Start for the hub at url, which another process may have.
func StartAt(url string) (*courier.Client, error) {
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	go func() { ow.CloseWithError(courier.ServeAt(placeAt(url), ir, ow)) }()
	return courier.NewClient(or, iw, func() error {
		iw.Close()
		or.Close()
		return nil
	}), nil
}

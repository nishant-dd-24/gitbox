//go:build integration

package test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
)

const fakeToken = "ghu_integrationTOKEN0123456789abcdefXYZ"

// fakeGitHub serves the device-flow endpoints and Git smart HTTP (git
// http-backend) for repositories created with addRepo. Pushing, and
// fetching a private repository, need the fake token.
type fakeGitHub struct {
	t        *testing.T
	srv      *httptest.Server
	projects string
	mu       sync.Mutex
	private  map[string]bool
	authSeen []string // Authorization header of each Git request
	polls    int
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	f := &fakeGitHub{t: t, projects: t.TempDir(), private: map[string]bool{}}
	backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + f.projects, "GIT_HTTP_EXPORT_ALL=1"}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+fakeToken))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			fmt.Fprintf(w, `{"device_code":"dc","user_code":"ABCD-1234","verification_uri":"%s/login/device","expires_in":900,"interval":5}`, f.srv.URL)
			return
		case "/login/oauth/access_token":
			f.mu.Lock()
			f.polls++
			n := f.polls
			f.mu.Unlock()
			if n == 1 {
				fmt.Fprint(w, `{"error":"authorization_pending"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token":"%s","token_type":"bearer","scope":"repo","expires_in":28800,"refresh_token":"ghr_refreshTOKENrefreshTOKEN0123"}`, fakeToken)
			return
		}
		a := r.Header.Get("Authorization")
		f.mu.Lock()
		f.authSeen = append(f.authSeen, a)
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
		priv := len(parts) == 3 && f.private[parts[0]+"/"+parts[1]]
		f.mu.Unlock()
		push := strings.Contains(r.URL.Path, "git-receive-pack") || r.URL.RawQuery == "service=git-receive-pack"
		if (push || priv) && a != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) git(dir string, args ...string) string {
	f.t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := c.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// addRepo creates owner/repo with one commit adding README.
func (f *fakeGitHub) addRepo(full string, private bool) string {
	src := f.t.TempDir()
	f.git(src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "README"), []byte("hello from "+full+"\n"), 0o644)
	f.git(src, "add", "README")
	f.git(src, "commit", "-q", "-m", "first")
	bare := filepath.Join(f.projects, full+".git")
	os.MkdirAll(filepath.Dir(bare), 0o755)
	f.git(src, "clone", "-q", "--bare", src, bare)
	f.git(bare, "config", "http.receivepack", "true")
	f.mu.Lock()
	f.private[full] = private
	f.mu.Unlock()
	return bare
}

// flow is a device flow against the fake that does not really sleep.
func (f *fakeGitHub) flow(t *testing.T) *auth.Flow {
	hc, err := auth.NewHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	return &auth.Flow{
		ClientID: "Iv1.fake", Scopes: []string{"repo"}, HTTP: hc,
		Endpoints: auth.Endpoints{DeviceCode: f.srv.URL + "/login/device/code", AccessToken: f.srv.URL + "/login/oauth/access_token"},
		Sleep:     func(context.Context, time.Duration) error { return nil },
	}
}

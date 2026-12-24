//go:build !windows && integration

package test

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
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
	ids      map[string]int64 // repository numbers, as GitHub's API gives them
	authSeen []string         // Authorization header of each Git request
	polls    int
	// repoAsked is the repository_id of the last token request ("" if none).
	repoAsked string
	// installed lists the repositories the app reaches for the user.
	installed []string
	// revokeStatus is what POST /credentials/revoke answers (0: 202,
	// which revokes the credential until the next sign-in issues it
	// again). revokes counts those requests; revokeBad lists any that
	// GitHub would refuse (authenticated, or not naming the credential).
	revokeStatus int
	revokes      int
	revokeBad    []string
	revoked      bool
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	f := &fakeGitHub{t: t, projects: t.TempDir(), private: map[string]bool{}, ids: map[string]int64{}}
	backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + f.projects, "GIT_HTTP_EXPORT_ALL=1"}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+fakeToken))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/device/code":
			fmt.Fprintf(w, `{"device_code":"dc","user_code":"ABCD-1234","verification_uri":"%s/login/device","expires_in":900,"interval":5}`, f.srv.URL)
			return
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			f.mu.Lock()
			f.polls++
			n := f.polls
			f.repoAsked = r.PostForm.Get("repository_id")
			pending := n == 1
			if !pending {
				f.revoked = false // a new sign-in issues the credential again
			}
			f.mu.Unlock()
			if pending {
				fmt.Fprint(w, `{"error":"authorization_pending"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token":"%s","token_type":"bearer","scope":"repo","expires_in":28800,"refresh_token":"ghr_refreshTOKENrefreshTOKEN0123"}`, fakeToken)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			f.api(w, r)
			return
		}
		a := r.Header.Get("Authorization")
		f.mu.Lock()
		f.authSeen = append(f.authSeen, a)
		if f.revoked && a == want {
			a = "revoked"
		}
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
	f.ids[full] = int64(1000 + len(f.ids))
	f.installed = append(f.installed, full)
	f.mu.Unlock()
	return bare
}

// api serves the REST calls Gitbox makes under /api: a repository's
// number (public repositories only, without a credential), and the
// repositories the app reaches (with the fake token).
func (f *fakeGitHub) api(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api")
	if path == "/credentials/revoke" {
		f.revokes++
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || string(b) != `{"credentials":["`+fakeToken+`"]}` {
			f.revokeBad = append(f.revokeBad, r.Method+" auth="+fmt.Sprint(r.Header.Get("Authorization") != "")+" body="+string(b))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		status := f.revokeStatus
		if status == 0 {
			status = http.StatusAccepted
		}
		f.revoked = f.revoked || status == http.StatusAccepted
		w.WriteHeader(status)
		return
	}
	if strings.HasPrefix(path, "/repos/") {
		full := strings.TrimPrefix(path, "/repos/")
		id, ok := f.ids[full]
		if !ok || f.private[full] || r.Header.Get("Authorization") != "" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"id":%d,"full_name":%q}`, id, full)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+fakeToken || f.revoked {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	reach := f.installed
	if f.repoAsked != "" {
		reach = nil
		for _, full := range f.installed {
			if fmt.Sprint(f.ids[full]) == f.repoAsked {
				reach = []string{full}
			}
		}
	}
	switch path {
	case "/user":
		fmt.Fprint(w, `{"login":"octo"}`)
	case "/user/installations":
		fmt.Fprint(w, `{"total_count":1,"installations":[{"id":1}]}`)
	case "/user/installations/1/repositories":
		var out []string
		for _, full := range reach {
			out = append(out, fmt.Sprintf(`{"id":%d,"full_name":%q}`, f.ids[full], full))
		}
		fmt.Fprintf(w, `{"total_count":%d,"repositories":[%s]}`, len(out), strings.Join(out, ","))
	default:
		http.NotFound(w, r)
	}
}

// flow is a device flow against the fake that does not really sleep.
func (f *fakeGitHub) flow(t *testing.T) *auth.Flow {
	hc, err := auth.NewHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	return &auth.Flow{
		ClientID: "Iv1.fake", Scopes: []string{"repo"}, HTTP: hc,
		Endpoints: auth.Endpoints{DeviceCode: f.srv.URL + "/login/device/code", AccessToken: f.srv.URL + "/login/oauth/access_token", API: f.srv.URL + "/api"},
		Sleep:     func(context.Context, time.Duration) error { return nil },
	}
}

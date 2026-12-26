package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// apiFake serves the REST calls LookupRepository and Reach make.
func apiFake(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *Flow {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/vnd.github+json" {
			http.Error(w, "bad request", 400)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	hc, err := NewHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	return &Flow{ClientID: "Iv1.test", HTTP: hc, Endpoints: Endpoints{API: srv.URL}}
}

func TestLookupRepository(t *testing.T) {
	var sawAuth []string
	fl := apiFake(t, func(w http.ResponseWriter, r *http.Request) {
		sawAuth = append(sawAuth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/repos/octo/hello":
			fmt.Fprint(w, `{"id":1296269,"full_name":"Octo/Hello","private":false}`)
		case "/repos/octo/other":
			fmt.Fprint(w, `{"id":7,"full_name":"octo/elsewhere"}`)
		case "/repos/octo/broken":
			fmt.Fprint(w, `{"id":0,"full_name":"octo/broken"}`)
		case "/repos/octo/moved":
			w.Header().Set("Location", "https://api.github.com/repositories/9")
			w.WriteHeader(http.StatusMovedPermanently)
		case "/repos/octo/limited":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		case "/repos/octo/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/repos/octo/down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	if id, err := fl.LookupRepository(ctx, "octo", "hello"); err != nil || id != 1296269 {
		t.Fatalf("hello: %d %v", id, err)
	}
	for repo, want := range map[string]string{
		"private": ErrNotVisible.Error(),
		"limited": ErrRateLimited.Error(),
		"busy":    ErrRateLimited.Error(),
		"other":   "another repository",
		"broken":  "malformed",
		"moved":   "has moved",
		"down":    "HTTP 502",
	} {
		id, err := fl.LookupRepository(ctx, "octo", repo)
		if err == nil || id != 0 || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %d %v, want %q", repo, id, err, want)
		}
	}
	if _, err := fl.LookupRepository(ctx, "octo", "private"); !errors.Is(err, ErrNotVisible) {
		t.Errorf("private: %v", err)
	}
	for _, a := range sawAuth {
		if a != "" {
			t.Fatalf("lookup sent a credential: %q", a)
		}
	}
	if _, err := (&Flow{HTTP: fl.HTTP}).LookupRepository(ctx, "o", "r"); err == nil {
		t.Fatal("lookup without an API address succeeded")
	}
}

// reachFake answers /user/installations with the given installations,
// each a list of "id:owner/name" repositories, served two per page.
func reachFake(t *testing.T, installs map[int][]string, extra func(w http.ResponseWriter, r *http.Request) bool) *Flow {
	return apiFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fakeToken {
			http.Error(w, "no credential", 401)
			return
		}
		if extra != nil && extra(w, r) {
			return
		}
		if r.URL.Path == "/user/installations" {
			var ids []string
			for id := range installs {
				ids = append(ids, fmt.Sprintf(`{"id":%d}`, id))
			}
			fmt.Fprintf(w, `{"total_count":%d,"installations":[%s]}`, len(ids), strings.Join(ids, ","))
			return
		}
		var inst, page int
		if _, err := fmt.Sscanf(r.URL.Path, "/user/installations/%d/repositories", &inst); err != nil {
			http.NotFound(w, r)
			return
		}
		fmt.Sscanf(r.URL.Query().Get("page"), "%d", &page)
		repos := installs[inst]
		var out []string
		for i := (page - 1) * 2; i < len(repos) && i < page*2; i++ {
			var rid int
			var name string
			fmt.Sscanf(strings.Replace(repos[i], ":", " ", 1), "%d %s", &rid, &name)
			out = append(out, fmt.Sprintf(`{"id":%d,"full_name":%q}`, rid, name))
		}
		fmt.Fprintf(w, `{"total_count":%d,"repositories":[%s]}`, len(repos), strings.Join(out, ","))
	})
}

func appToken(t *testing.T) *Token {
	s, err := NewSecret([]byte(fakeToken))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Wipe() })
	return &Token{Secret: s, Kind: KindApp}
}

func TestReach(t *testing.T) {
	ctx := context.Background()
	tok := appToken(t)

	only := reachFake(t, map[int][]string{11: {"42:octo/hello"}}, nil)
	if r, err := only.Reach(ctx, tok, "octo/hello", 42, 0); err != nil || !r.Only || r.Repositories != 1 {
		t.Fatalf("bound: %+v %v", r, err)
	}
	if r, err := only.Reach(ctx, tok, "Octo/Hello", 0, 0); err != nil || !r.Only {
		t.Fatalf("by name: %+v %v", r, err)
	}
	if r, err := only.Reach(ctx, tok, "octo/hello", 43, 0); err != nil || r.Includes || r.Only {
		t.Fatalf("wrong id: %+v %v", r, err)
	}

	many := reachFake(t, map[int][]string{11: {"42:octo/hello", "1:octo/a", "2:octo/b"}, 12: {"3:org/c", "4:org/d"}}, nil)
	r, err := many.Reach(ctx, tok, "octo/hello", 42, 0)
	if err != nil || !r.Includes || r.Only || r.Repositories != 5 {
		t.Fatalf("many: %+v %v", r, err)
	}
	if r, err := many.Reach(ctx, tok, "octo/missing", 0, 0); err != nil || r.Includes {
		t.Fatalf("not installed: %+v %v", r, err)
	}

	if _, err := many.Reach(ctx, &Token{Secret: tok.Secret, Kind: KindOAuth}, "octo/hello", 42, 0); err == nil {
		t.Fatal("OAuth token checked as an app token")
	}

	short := reachFake(t, map[int][]string{11: {"42:octo/hello"}}, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/user/installations/") {
			fmt.Fprint(w, `{"total_count":3,"repositories":[]}`)
			return true
		}
		return false
	})
	if _, err := short.Reach(ctx, tok, "octo/hello", 42, 0); err == nil {
		t.Fatal("inconsistent repository list accepted")
	}
	tooMany := reachFake(t, nil, func(w http.ResponseWriter, r *http.Request) bool {
		fmt.Fprint(w, `{"total_count":500,"installations":[]}`)
		return true
	})
	if _, err := tooMany.Reach(ctx, tok, "octo/hello", 42, 0); err == nil {
		t.Fatal("installation count mismatch accepted")
	}
	refused := reachFake(t, nil, func(w http.ResponseWriter, r *http.Request) bool {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	})
	if _, err := refused.Reach(ctx, tok, "octo/hello", 42, 0); err == nil || strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("refused: %v", err)
	}
	tok.Secret.Wipe()
	if _, err := many.Reach(ctx, tok, "octo/hello", 42, 0); !errors.Is(err, ErrWiped) {
		t.Fatalf("wiped token used: %v", err)
	}
}

// A project of size 0 has no files yet; one whose size GitHub leaves out is
// not taken for one. "All" counts on the account's own installation only.
func TestReachEmptyAndAll(t *testing.T) {
	const me = 4711
	install := func(selection string, account int64) string {
		return fmt.Sprintf(`{"id":11,"repository_selection":%q,"account":{"id":%d}}`, selection, account)
	}
	for name, c := range map[string]struct {
		install string
		me      int64
		all     bool
	}{
		"all of the account's own":  {install("all", me), me, true},
		"all of another account's":  {install("all", 99), me, false},
		"some of the account's own": {install("selected", me), me, false},
		"nobody knows whose":        {install("all", 0), 0, false},
		"GitHub says nothing of it": {`{"id":11}`, me, false},
	} {
		t.Run(name, func(t *testing.T) {
			fl := reachFake(t, nil, func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/user/installations" {
					fmt.Fprintf(w, `{"total_count":1,"installations":[%s]}`, c.install)
				} else {
					fmt.Fprint(w, `{"total_count":3,"repositories":[{"id":1,"full_name":"octo-student/New","size":0},{"id":2,"full_name":"octo-student/Old","size":12},{"id":3,"full_name":"octo-student/Unsaid"}]}`)
				}
				return true
			})
			r, err := fl.Reach(context.Background(), appToken(t), "", 0, c.me)
			if err != nil || len(r.Names) != 3 || strings.Join(r.Empty, " ") != "octo-student/New" || r.All != c.all {
				t.Errorf("%+v %v", r, err)
			}
		})
	}
}

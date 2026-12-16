package auth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// revokeFake is GitHub's revocation endpoint and GET /user. accept is the
// status POST /credentials/revoke answers; after a 202, /user answers 401
// once lateBy checks have passed (lateBy < 0: never).
type revokeFake struct {
	mu      sync.Mutex
	accept  int
	lateBy  int
	posts   int
	checks  int
	revoked bool
	bad     []string // what the fake saw that GitHub would refuse
}

func (rf *revokeFake) flow(t *testing.T) *Flow {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rf.mu.Lock()
		defer rf.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/credentials/revoke":
			rf.posts++
			if r.Header.Get("Authorization") != "" {
				rf.bad = append(rf.bad, "authenticated revocation request")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			b, _ := io.ReadAll(r.Body)
			if string(b) != `{"credentials":["`+fakeToken+`"]}` || r.Header.Get("Content-Type") != "application/json" {
				rf.bad = append(rf.bad, "body "+string(b))
			}
			w.WriteHeader(rf.accept)
			rf.revoked = rf.accept == http.StatusAccepted
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			rf.checks++
			if r.Header.Get("Authorization") != "Bearer "+fakeToken {
				rf.bad = append(rf.bad, "check without the credential")
			}
			if rf.revoked && rf.lateBy >= 0 && rf.checks > rf.lateBy {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, `{"login":"octo"}`)
		default:
			rf.bad = append(rf.bad, r.Method+" "+r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	hc, err := NewHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	return &Flow{HTTP: hc, Endpoints: Endpoints{API: srv.URL},
		Sleep: func(context.Context, time.Duration) error { return nil }}
}

func TestRevoke(t *testing.T) {
	for _, c := range []struct {
		name   string
		accept int
		lateBy int
		want   Revocation
		checks int
		errHas string
	}{
		{"confirmed at once", http.StatusAccepted, 0, RevokeConfirmed, 1, ""},
		{"confirmed after GitHub's queue", http.StatusAccepted, 2, RevokeConfirmed, 3, ""},
		{"accepted but still working", http.StatusAccepted, -1, RevokeRequested, len(revokeChecks), "still worked"},
		{"refused", http.StatusUnprocessableEntity, 0, RevokeNotDone, 0, "HTTP 422"},
		{"rate limited", http.StatusForbidden, 0, RevokeNotDone, 0, "60 an hour"},
		{"server error", http.StatusInternalServerError, 0, RevokeNotDone, 0, "HTTP 500"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rf := &revokeFake{accept: c.accept, lateBy: c.lateBy}
			got, err := rf.flow(t).Revoke(context.Background(), appToken(t))
			if got != c.want || (c.errHas == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.errHas) {
				t.Fatalf("got %v, %v; want %v, error with %q", got, err, c.want, c.errHas)
			}
			if err != nil && strings.Contains(err.Error(), fakeToken) {
				t.Fatal("the error holds the credential")
			}
			if rf.posts != 1 || rf.checks != c.checks || len(rf.bad) > 0 {
				t.Fatalf("posts %d checks %d (want 1, %d); refused by GitHub: %q", rf.posts, rf.checks, c.checks, rf.bad)
			}
		})
	}
}

func TestRevokeUnreachableOrRedirected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.invalid/collect", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	hc, _ := NewHTTPClient("")
	f := &Flow{HTTP: hc, Endpoints: Endpoints{API: srv.URL}, Sleep: func(context.Context, time.Duration) error { return nil }}
	if got, err := f.Revoke(context.Background(), appToken(t)); got != RevokeNotDone || err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("redirect: %v %v", got, err)
	}
	srv.Close()
	got, err := f.Revoke(context.Background(), appToken(t))
	if got != RevokeNotDone || err == nil || !strings.Contains(err.Error(), "cannot reach") || strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("closed server: %v %v", got, err)
	}
	if got, err := (&Flow{HTTP: hc}).Revoke(context.Background(), appToken(t)); got != RevokeNotDone || err == nil {
		t.Fatalf("no API: %v %v", got, err)
	}
	tok := appToken(t)
	tok.Secret.Wipe()
	if got, err := f.Revoke(context.Background(), tok); got != RevokeNotDone || err == nil {
		t.Fatalf("wiped: %v %v", got, err)
	}
}

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

const fakeToken = "ghu_0123456789abcdefghijABCDEFGHIJ0123"

func TestSecretUseAndWipe(t *testing.T) {
	src := []byte("ghu_secretvalue")
	s, err := NewSecret(src)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(s) != "[credential]" || fmt.Sprintf("%#v", s) != "[credential]" {
		t.Fatal("secret formats as its value")
	}
	if _, err := json.Marshal(s); err == nil {
		t.Fatal("secret serialised")
	}
	var got string
	if err := s.Use(func(b []byte) error { got = string(b); return nil }); err != nil || got != "ghu_secretvalue" {
		t.Fatalf("Use: %q %v", got, err)
	}
	t.Logf("locked in memory: %v", s.Locked())
	if err := s.Wipe(); err != nil {
		t.Fatal(err)
	}
	if !s.Wiped() || s.Use(func([]byte) error { return nil }) != ErrWiped {
		t.Fatal("wiped secret still usable")
	}
	if err := s.Wipe(); err != nil {
		t.Fatal("second wipe:", err)
	}
	if _, err := NewSecret(nil); err == nil {
		t.Fatal("empty secret accepted")
	}
}

// fakeGitHub serves the two device-flow endpoints. tokenReplies are
// returned in order, one per poll.
type fakeGitHub struct {
	srv          *httptest.Server
	mu           sync.Mutex
	polls        int
	tokenReplies []string
	deviceReply  func(base string) string
	forms        []string
}

func newFake(t *testing.T, replies ...string) *fakeGitHub {
	f := &fakeGitHub{tokenReplies: replies}
	f.deviceReply = func(base string) string {
		return fmt.Sprintf(`{"device_code":"dc-123","user_code":"WDJB-MJHT","verification_uri":"%s/login/device","expires_in":900,"interval":5}`, base)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Accept") != "application/json" {
			http.Error(w, "bad request", 400)
			return
		}
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.forms = append(f.forms, r.URL.Path+"?"+r.PostForm.Encode())
		switch r.URL.Path {
		case "/login/device/code":
			fmt.Fprint(w, f.deviceReply(f.srv.URL))
		case "/login/oauth/access_token":
			if f.polls >= len(f.tokenReplies) {
				http.Error(w, "no more replies", 500)
				return
			}
			fmt.Fprint(w, f.tokenReplies[f.polls])
			f.polls++
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) flow(t *testing.T) (*Flow, *[]time.Duration) {
	hc, err := NewHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	now := time.Unix(1_700_000_000, 0)
	return &Flow{
		ClientID: "Iv1.test", Scopes: []string{"repo"},
		Endpoints: Endpoints{DeviceCode: f.srv.URL + "/login/device/code", AccessToken: f.srv.URL + "/login/oauth/access_token"},
		HTTP:      hc,
		Now:       func() time.Time { return now },
		Sleep: func(ctx context.Context, d time.Duration) error {
			slept = append(slept, d)
			now = now.Add(d)
			return ctx.Err()
		},
	}, &slept
}

func TestDeviceFlowSuccess(t *testing.T) {
	f := newFake(t,
		`{"error":"authorization_pending"}`,
		`{"error":"slow_down","interval":10}`,
		`{"error":"authorization_pending"}`,
		`{"access_token":"`+fakeToken+`","token_type":"bearer","scope":"repo","expires_in":28800,"refresh_token":"ghr_refreshrefreshrefresh0123456789"}`,
	)
	fl, slept := f.flow(t)
	c, err := fl.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.UserCode != "WDJB-MJHT" || !strings.HasSuffix(c.VerificationURI, "/login/device") {
		t.Fatalf("code %+v", c)
	}
	if d := c.Describe(); !strings.Contains(d, "on your phone") || !strings.Contains(d, "WDJB-MJHT") || strings.Contains(d, "dc-123") {
		t.Fatalf("describe: %s", d)
	}
	tok, err := fl.Wait(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer tok.Secret.Wipe()
	want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second}
	if fmt.Sprint(*slept) != fmt.Sprint(want) {
		t.Errorf("poll intervals %v, want %v", *slept, want)
	}
	var got string
	tok.Secret.Use(func(b []byte) error { got = string(b); return nil })
	if got != fakeToken || tok.Expires.IsZero() || len(tok.Scopes) != 1 || tok.Kind != KindApp {
		t.Fatalf("token %q %+v", got, tok)
	}
	if !strings.Contains(f.forms[0], "client_id=Iv1.test") || !strings.Contains(f.forms[0], "scope=repo") {
		t.Errorf("device request %s", f.forms[0])
	}
	if !strings.Contains(f.forms[1], "grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Adevice_code") || !strings.Contains(f.forms[1], "device_code=dc-123") {
		t.Errorf("token request %s", f.forms[1])
	}
	if strings.Contains(f.forms[1], "repository_id") {
		t.Errorf("repository_id sent without one: %s", f.forms[1])
	}
}

func TestDeviceFlowAsksForOneRepository(t *testing.T) {
	f := newFake(t, `{"access_token":"gho_0123456789abcdefghijABCDEFGHIJ0123","token_type":"bearer","scope":"repo"}`)
	fl, _ := f.flow(t)
	fl.RepositoryID = 4242
	c, err := fl.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := fl.Wait(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer tok.Secret.Wipe()
	if !strings.Contains(f.forms[1], "repository_id=4242") {
		t.Errorf("token request %s", f.forms[1])
	}
	if tok.Kind != KindOAuth || !tok.Expires.IsZero() {
		t.Errorf("token %+v", tok)
	}
}

func TestDeviceFlowEndings(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  error
		text  string
	}{
		{"denied", `{"error":"access_denied"}`, ErrDenied, ""},
		{"expired", `{"error":"expired_token"}`, ErrExpired, ""},
		{"disabled", `{"error":"device_flow_disabled"}`, nil, "does not allow device sign-in"},
		{"odd error", `{"error":"<script>"}`, nil, "GitHub returned an error"},
		{"no token", `{"token_type":"bearer"}`, nil, "no usable token"},
		{"bad token chars", `{"access_token":"gh u\n","token_type":"bearer"}`, nil, "no usable token"},
		{"wrong type", `{"access_token":"` + fakeToken + `","token_type":"mac"}`, nil, "unexpected token type"},
		{"not json", `<html>`, nil, "not valid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t, tc.reply)
			fl, _ := f.flow(t)
			c, err := fl.Start(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			tok, err := fl.Wait(context.Background(), c)
			if tok != nil || err == nil {
				t.Fatalf("got token %v err %v", tok, err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
			if tc.text != "" && !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("err %q, want %q", err, tc.text)
			}
			if strings.Contains(err.Error(), fakeToken) || strings.Contains(err.Error(), "<script>") {
				t.Fatalf("error echoes response content: %v", err)
			}
		})
	}
}

func TestDeviceFlowExpiresWhilePending(t *testing.T) {
	replies := make([]string, 400)
	for i := range replies {
		replies[i] = `{"error":"authorization_pending"}`
	}
	f := newFake(t, replies...)
	fl, slept := f.flow(t)
	c, err := fl.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Wait(context.Background(), c); !errors.Is(err, ErrExpired) {
		t.Fatalf("err %v", err)
	}
	if n := len(*slept); n < 170 || n > 180 {
		t.Fatalf("%d polls in 900 s at 5 s", n)
	}
}

// cutOff fails or spoils the polls that are named, counted from 1.
type cutOff struct {
	http.RoundTripper
	how   map[int]string
	polls int
}

func (c *cutOff) RoundTrip(r *http.Request) (*http.Response, error) {
	how := ""
	if strings.HasSuffix(r.URL.Path, "/access_token") {
		c.polls++
		if how = c.how[c.polls]; how == "" {
			how = c.how[0]
		}
	}
	switch how {
	case "gone":
		return nil, errors.New("no route to host")
	case "half":
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(io.MultiReader(strings.NewReader(`{"err`), iotest.ErrReader(io.ErrUnexpectedEOF)))}, nil
	case "502":
		return &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<html>"))}, nil
	}
	return c.RoundTripper.RoundTrip(r)
}

// A network that is gone for a while does not end the sign-in: the user may
// be typing the code just then. Found on github.com.
func TestDeviceFlowOutage(t *testing.T) {
	const pending = `{"error":"authorization_pending"}`
	f := newFake(t, pending, `{"error":"slow_down","interval":10}`, pending, `{"access_token":"`+fakeToken+`","token_type":"bearer"}`)
	fl, slept := f.flow(t)
	fl.HTTP.Transport = &cutOff{RoundTripper: fl.HTTP.Transport, how: map[int]string{2: "gone", 3: "half", 4: "502", 5: "gone", 8: "gone"}}
	c, err := fl.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := fl.Wait(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer tok.Secret.Wipe()
	want := "[5s 5s 10s 20s 30s 30s 10s 10s 20s]"
	if got := fmt.Sprint(*slept); got != want {
		t.Errorf("waited %s, want %s", got, want)
	}

	// Gone for good: it ends with the code, and says why.
	f = newFake(t)
	fl, slept = f.flow(t)
	fl.HTTP.Transport = &cutOff{RoundTripper: fl.HTTP.Transport, how: map[int]string{0: "gone"}}
	if c, err = fl.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Wait(context.Background(), c); !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrExpired) {
		t.Errorf("no network at all: %v", err)
	}
	if n := len(*slept); n < 25 || n > 35 {
		t.Errorf("%d polls in 900 s without a network", n)
	}
}

func TestDeviceFlowCancel(t *testing.T) {
	f := newFake(t, `{"error":"authorization_pending"}`)
	fl, _ := f.flow(t)
	fl.Sleep, fl.Now = nil, nil // real clock
	c, err := fl.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel(errors.New("interrupted")) }()
	start := time.Now()
	if _, err := fl.Wait(ctx, c); err == nil || err.Error() != "interrupted" {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("cancel took too long")
	}
}

func TestDeviceStartRefusals(t *testing.T) {
	t.Run("no client id", func(t *testing.T) {
		f := newFake(t)
		fl, _ := f.flow(t)
		fl.ClientID = ""
		if _, err := fl.Start(context.Background()); !errors.Is(err, ErrNoClient) {
			t.Fatal(err)
		}
	})
	for name, reply := range map[string]string{
		"other host":     `{"device_code":"d","user_code":"ABCD-EFGH","verification_uri":"https://evil.example/login/device","expires_in":900,"interval":5}`,
		"query in uri":   `{"device_code":"d","user_code":"ABCD-EFGH","verification_uri":"%s/login/device?x=1","expires_in":900,"interval":5}`,
		"bad user code":  `{"device_code":"d","user_code":"abcd efgh","verification_uri":"%s/login/device","expires_in":900,"interval":5}`,
		"long lifetime":  `{"device_code":"d","user_code":"ABCD-EFGH","verification_uri":"%s/login/device","expires_in":99999,"interval":5}`,
		"error":          `{"error":"incorrect_client_credentials"}`,
		"no device code": `{"user_code":"ABCD-EFGH","verification_uri":"%s/login/device","expires_in":900}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.deviceReply = func(base string) string {
				if strings.Contains(reply, "%s") {
					return fmt.Sprintf(reply, base)
				}
				return reply
			}
			fl, _ := f.flow(t)
			if c, err := fl.Start(context.Background()); err == nil {
				t.Fatalf("accepted: %+v", c)
			}
		})
	}
}

// A client ID GitHub does not know gets its 404, with a text for people in
// place of an error code; the message names the setting (F-23).
func TestDeviceStartUnknownClient(t *testing.T) {
	for _, body := range []string{`{"error":"Not Found"}`, `{}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, body)
		}))
		hc, _ := NewHTTPClient("")
		fl := &Flow{ClientID: "Iv1.unknown", HTTP: hc, Endpoints: Endpoints{DeviceCode: srv.URL + "/code", AccessToken: srv.URL + "/token"}}
		if _, err := fl.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "auth.client_id") {
			t.Errorf("%s: %v", body, err)
		}
		srv.Close()
	}
}

func TestNoRedirectsFollowed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect followed")
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	hc, _ := NewHTTPClient("")
	fl := &Flow{ClientID: "x", HTTP: hc, Endpoints: Endpoints{DeviceCode: srv.URL + "/code", AccessToken: srv.URL + "/token"}}
	if _, err := fl.Start(context.Background()); err == nil {
		t.Fatal("redirect accepted")
	}
	if _, err := NewHTTPClient("socks5://x:1"); err == nil {
		t.Fatal("bad upstream proxy accepted")
	}
}

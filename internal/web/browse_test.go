package web

import (
	"errors"
	"testing"
	"time"
)

func TestBrowse(t *testing.T) {
	opened, fails := 0, error(nil)
	r := newAPIRig(t, func(o *Options) { o.Browse = func() error { opened++; return fails } })
	ask := func(body any, want, times int) {
		t.Helper()
		opened = 0
		if code, out := r.call("POST", "/api/backup/browse", body); code != want || opened != times {
			t.Errorf("%v: answered %d %v, opened %d times", body, code, out, opened)
		}
	}
	none := map[string]any{}
	ask(none, 409, 0) // no code waits
	r.api.ShowSignIn(&SignInCode{URI: SignInPage, Code: "ABCD-1234", Expires: time.Now().Add(time.Minute)})
	ask(none, 200, 1)
	// The page has no say in what is opened.
	for _, k := range []string{"uri", "url", "address", "path", "code"} {
		ask(map[string]any{k: "https://example.com"}, 400, 0)
		ask(map[string]any{k: SignInPage}, 400, 0)
	}
	ask("https://example.com", 400, 0)
	fails = errors.New("no browser")
	ask(none, 409, 1)
	// A code of another GitHub is not for that page.
	r.api.ShowSignIn(&SignInCode{URI: "https://github.example.com/login/device", Code: "ABCD-1234", Expires: time.Now().Add(time.Minute)})
	ask(none, 409, 0)

	r = newAPIRig(t, nil)
	r.api.ShowSignIn(&SignInCode{URI: SignInPage, Code: "ABCD-1234", Expires: time.Now().Add(time.Minute)})
	ask(none, 409, 0)
}

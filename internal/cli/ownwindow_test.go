package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/web"
)

// A student's page opens in a window of its own; the browser is the way back
// when that is missing, or shows nothing (S-13).
func TestWindowOfItsOwn(t *testing.T) {
	was, wasWindow, wasAnswers := openBrowser, openWindow, windowAnswers
	defer func() { openBrowser, openWindow, windowAnswers = was, wasWindow, wasAnswers }()
	windowAnswers = time.Second
	for _, c := range []struct {
		name    string
		managed bool
		window  func(enter func()) error // nil has none on this system
		want    string
	}{
		{"it works", true, func(enter func()) error { enter(); return nil }, "window"},
		{"it is slow", true, func(enter func()) error { time.AfterFunc(300*time.Millisecond, enter); return nil }, "window"},
		{"there is no Edge", true, func(func()) error { return errors.New("Edge is not on this PC") }, "window browser"},
		{"it shows nothing", true, func(func()) error { return nil }, "window browser"},
		{"another system", true, nil, "browser"},
		{"not a student's", false, func(func()) error { return nil }, "browser"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var opened []string
			note := func(s string) { mu.Lock(); opened = append(opened, s); mu.Unlock() }
			dir := t.TempDir()
			os.Chmod(dir, 0o700)
			var code string
			srv, err := web.Listen(web.Config{RuntimeDir: dir, API: http.NotFoundHandler(), NewCode: func(_, c string) { code = c }})
			if err != nil {
				t.Fatal(err)
			}
			go srv.Serve()
			defer srv.Close()
			base := "http://127.0.0.1:" + strconv.Itoa(srv.Port())
			enter := func() {
				r, _ := http.NewRequest("POST", base+"/auth", strings.NewReader(url.Values{"code": {code}}.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Header.Set("Origin", base)
				if res, err := http.DefaultClient.Do(r); err != nil || res.StatusCode != 200 {
					t.Errorf("signing in: %v %v", res, err)
				}
			}
			openBrowser = func(_ context.Context, path string) error {
				note("browser")
				if path != srv.LaunchPath() {
					t.Errorf("the browser got %s", path)
				}
				return nil
			}
			openWindow = nil
			if c.window != nil {
				openWindow = func(context.Context, string) error { note("window"); return c.window(enter) }
			}
			p := &webPage{managed: c.managed, srv: srv, opened: make(chan error, 2), gone: make(chan struct{})}
			if err := p.show(t.Context(), srv.LaunchPath()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(windowAnswers + 500*time.Millisecond)
			close(p.gone)
			mu.Lock()
			defer mu.Unlock()
			if got := strings.Join(opened, " "); got != c.want {
				t.Errorf("opened %q, want %q", got, c.want)
			}
		})
	}
}

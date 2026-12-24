//go:build !windows

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

const nativeMode = "in Trusted Mode: local steps through gitbox __gitop --native, network steps through a transfer repository"

// courier stands in for the network step's sandbox: the same helper,
// run in process in the transfer repository, against remote.
type courier struct {
	area, url string
	l         *local
}

func (c courier) Do(dir string, request []byte) ([]byte, error) {
	remote := c.url + "/" + filepath.Base(c.l.remote)
	return json.Marshal(gitop.RunTransfer(filepath.Join(c.area, dir), remote, bytes.NewReader(request)))
}

// runNative makes l carry out its steps as Trusted Mode does, with the
// gitbox binary bin, and returns the watch that checks every journey's
// plans as Trusted Mode checks them.
func runNative(t *testing.T, l *local, bin string) Watch {
	r, err := trusted.Open(l.dir, trusted.Places{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	objects, format, err := trusted.ObjectsOf(context.Background(), l.dir)
	if err != nil {
		t.Fatal(err)
	}
	area := t.TempDir()
	// The transfer repository reaches GitHub over HTTP only, as the
	// broker serves it; here Git's own HTTP backend serves remote.
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{
			"GIT_PROJECT_ROOT=" + filepath.Dir(l.remote), "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.receivepack", "GIT_CONFIG_VALUE_0=true",
		}}).ServeHTTP(w, r)
	}))
	t.Cleanup(gh.Close)
	n := &trusted.Native{Repo: r, Self: bin, BeforeWrite: func(context.Context, string) error { return nil },
		Net: &trusted.Network{Area: area, Objects: objects, Format: format,
			Open: func(context.Context) (trusted.Courier, func(), error) {
				return courier{area: area, url: gh.URL, l: l}, func() {}, nil
			}}}
	l.native = func(ctx context.Context, c Call) ([]byte, error) {
		return n.Run(ctx, c.Name, c.Request, c.Write, c.Network)
	}
	return r
}

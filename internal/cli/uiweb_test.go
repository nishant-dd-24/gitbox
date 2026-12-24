//go:build !windows

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// needRuntimeBase skips where the host has no private directory in
// memory (the web interface refuses to start there, which
// TestWebNeedsAPrivateDirectory covers where it can).
func needRuntimeBase(t *testing.T) {
	t.Helper()
	if _, _, err := runtimedir.Base(); err != nil {
		t.Skipf("no runtime directory here: %v", err)
	}
}

func webConfig(t *testing.T, iface string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(`{"profile":"standard","ui":{"interface":"`+iface+`","explanations":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestWebFixedPortFailsClosed(t *testing.T) {
	needRuntimeBase(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	var out, errb bytes.Buffer
	opts := &Options{Command: CmdUI, Repo: "octo/hello", Web: true, UIPort: port, NoOpen: true}
	code := runUI(context.Background(), opts, webConfig(t, "tui"), Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
	if code != ExitUsage || !strings.Contains(errb.String(), "cannot use port "+strconv.Itoa(port)) || !strings.Contains(errb.String(), "--ui-port") {
		t.Fatalf("%d %q %q", code, out.String(), errb.String())
	}
	if out.Len() != 0 {
		t.Errorf("printed a way in although nothing listens: %q", out.String())
	}
}

// TestWebRestartLeavesNoDirectory: getting the sandbox ready can restart
// Gitbox in a systemd scope, which replaces the process without any
// cleanup, so the interface's private directory may not exist by then.
func TestWebRestartLeavesNoDirectory(t *testing.T) {
	base := memoryRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := prepareSandbox
	t.Cleanup(func() { prepareSandbox = old })
	restarts := 0
	prepareSandbox = func(context.Context, *Options, *config.Config, Env) (*session.Params, *backend.Selected, func(), int) {
		restarts++
		if ids, err := runtimedir.List(base); err != nil || len(ids) != 0 {
			t.Errorf("runtime directories at the restart: %v %v", ids, err)
		}
		cancel() // the interface starts without a sandbox, and stops
		return nil, nil, nil, ExitFailure
	}
	var out, errb bytes.Buffer
	opts := &Options{Command: CmdUI, Repo: "octo/hello", Web: true, NoOpen: true}
	code := runUI(ctx, opts, webConfig(t, "tui"), Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
	if code != ExitOK || restarts != 1 || !launchLine.MatchString(out.String()) {
		t.Fatalf("exit %d, %d restarts\n%s\n%s", code, restarts, out.String(), errb.String())
	}
	if ids, _ := runtimedir.List(base); len(ids) != 0 {
		t.Errorf("the interface left %v", ids)
	}
}

// TestWebHangUp: a closed terminal (F-12) ended the interface without any
// cleanup and left its private directory. Started with nohup, it stays.
func TestWebHangUp(t *testing.T) {
	base := memoryRuntime(t)
	cfg := filepath.Join(t.TempDir(), "c.json")
	root := filepath.Join(t.TempDir(), "gitbox", "workspaces")
	if err := os.WriteFile(cfg, []byte(`{"profile":"standard","workspace_root":"`+root+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(scopeEnv, "1") // a restart in a scope would lose "__main"
	for _, ignored := range []bool{false, true} {
		cmd := `exec "$0" __main ui default --web --no-open --config "$1"`
		if ignored {
			cmd = `trap "" HUP; ` + cmd
		}
		out := &syncBuf{}
		c := exec.Command("/bin/sh", "-c", cmd, os.Args[0], cfg)
		c.Stdout, c.Stderr = out, out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill() })
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		waitFor(t, "the interface", out, func() bool { return strings.Contains(out.String(), "Ctrl-C") })
		// Twice, as the kernel and the shell each send one.
		c.Process.Signal(syscall.SIGHUP)
		c.Process.Signal(syscall.SIGHUP)
		if ignored {
			select {
			case err := <-done:
				t.Fatalf("a hang-up that was to be ignored ended it: %v\n%s", err, out.String())
			case <-time.After(300 * time.Millisecond):
			}
			c.Process.Signal(os.Interrupt)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ended with %v\n%s", err, out.String())
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("still running:\n%s", out.String())
		}
		if ids, err := runtimedir.List(base); err != nil || len(ids) != 0 {
			t.Errorf("the interface left %v %v", ids, err)
		}
	}
}

var launchLine = regexp.MustCompile(`(?m)^  (/\S+/launch\.html)$`)
var addrLine = regexp.MustCompile(`at (http://127\.0\.0\.1:\d+)/ on this computer only`)
var codeLine = regexp.MustCompile(`type the page code ([A-Z0-9]{3} [A-Z0-9]{3} [A-Z0-9]{3})\.`)

func TestWebSignInFromTheTerminal(t *testing.T) {
	needRuntimeBase(t)
	for _, viaConfig := range []bool{false, true} {
		t.Run(map[bool]string{false: "flag", true: "config"}[viaConfig], func(t *testing.T) {
			opened := make(chan string, 1)
			old := openBrowser
			openBrowser = func(_ context.Context, path string) error { opened <- path; return errors.New("no browser in tests") }
			defer func() { openBrowser = old }()
			t.Setenv("DISPLAY", ":0")
			t.Setenv("WAYLAND_DISPLAY", "")
			opts := &Options{Command: CmdUI, Repo: "octo/hello", Web: !viaConfig}
			iface := "tui"
			if viaConfig {
				iface = "web"
			}
			ctx, cancel := context.WithCancel(context.Background())
			out, errb := &syncBuf{}, &syncBuf{}
			done := make(chan int, 1)
			go func() {
				done <- runUI(ctx, opts, webConfig(t, iface), Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errb})
			}()
			var launch, addr, code string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				s := out.String()
				if m := launchLine.FindStringSubmatch(s); m != nil && addrLine.MatchString(s) && codeLine.MatchString(s) {
					launch, addr, code = m[1], addrLine.FindStringSubmatch(s)[1], codeLine.FindStringSubmatch(s)[1]
					break
				}
			}
			if launch == "" {
				cancel()
				t.Fatalf("no way in printed: %q %q", out.String(), errb.String())
			}
			// The browser is given the file's path alone.
			select {
			case p := <-opened:
				if p != launch {
					t.Errorf("opened %q, not %q", p, launch)
				}
			case <-time.After(3 * time.Second):
				t.Error("no browser was opened with a desktop present")
			}
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && !strings.Contains(errb.String(), "open the file above yourself"); time.Sleep(20 * time.Millisecond) {
			}
			if !strings.Contains(errb.String(), "open the file above yourself") {
				t.Errorf("a browser that did not open was not said: %q", errb.String())
			}
			fi, err := os.Stat(launch)
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("launch file: %v %v", fi, err)
			}
			if di, err := os.Stat(filepath.Dir(launch)); err != nil || di.Mode().Perm() != 0o700 {
				t.Fatalf("launch directory: %v %v", di, err)
			}
			page, _ := os.ReadFile(launch)
			tok := regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`).FindSubmatch(page)
			if tok == nil {
				t.Fatalf("no token in the launch file: %s", page)
			}
			if strings.Contains(out.String(), string(tok[1])) || strings.Contains(errb.String(), string(tok[1])) {
				t.Fatal("the token reached the terminal")
			}
			// What the browser does with the launch file.
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, _ := http.NewRequest("POST", addr+"/auth", strings.NewReader(url.Values{"t": {string(tok[1])}}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", "null")
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 200 || len(res.Cookies()) != 1 {
				t.Fatalf("sign-in: %d %v", res.StatusCode, res.Cookies())
			}
			cookie := res.Cookies()[0]
			if _, err := os.Stat(launch); !os.IsNotExist(err) {
				t.Errorf("the launch file outlived its token: %v", err)
			}
			req, _ = http.NewRequest("GET", addr+"/", nil)
			req.AddCookie(cookie)
			if res, err = client.Do(req); err != nil || res.StatusCode != 200 {
				t.Fatalf("signed-in page: %v %v", res, err)
			}
			res.Body.Close()
			// The page's state names the workspace, and either the
			// sandbox the operations run in or why none can start here.
			req, _ = http.NewRequest("GET", addr+"/api/state", nil)
			req.AddCookie(cookie)
			stRes, err := client.Do(req)
			if err != nil || stRes.StatusCode != 200 {
				t.Fatalf("state: %v %v", stRes, err)
			}
			var st struct {
				Repo    string   `json:"repo"`
				Sandbox string   `json:"sandbox"`
				Blocked []string `json:"blocked"`
			}
			json.NewDecoder(stRes.Body).Decode(&st)
			stRes.Body.Close()
			if st.Repo != "octo/hello" || (st.Sandbox == "") == (len(st.Blocked) == 0) {
				t.Errorf("state: %+v", st)
			}
			// The code was spent with the token.
			req, _ = http.NewRequest("POST", addr+"/auth", strings.NewReader(url.Values{"code": {code}}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if res, err = client.Do(req); err != nil || res.StatusCode == 200 {
				t.Fatalf("the spent code still works: %v %v", res, err)
			}
			res.Body.Close()
			cancel()
			select {
			case c := <-done:
				if c != ExitOK {
					t.Errorf("exit %d", c)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("did not stop")
			}
			if _, err := os.Stat(filepath.Dir(launch)); !os.IsNotExist(err) {
				t.Errorf("the private directory outlived the interface: %v", err)
			}
			if _, err := http.Get(addr + "/login"); err == nil {
				t.Error("still listening after it stopped")
			}
		})
	}
}

// TestOpenBrowserDoesNotWaitForTheBrowser: xdg-open leaves the browser
// running with the output it was given. Gitbox waits for xdg-open alone,
// stops waiting when it is told to stop, and never stops the browser.
func TestOpenBrowserDoesNotWaitForTheBrowser(t *testing.T) {
	for _, c := range []struct {
		name, script string
		cancel       bool
		wantErr      bool
	}{
		{name: "browser in the background", script: "sleep 8 &\necho $! > \"$PIDFILE\"\n"},
		{name: "browser in the foreground", script: "echo $$ > \"$PIDFILE\"\nexec sleep 8\n", cancel: true},
		{name: "no browser", script: "echo none >&2\nexit 3\n", wantErr: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			pidfile := filepath.Join(dir, "pid")
			if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\n"+c.script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			t.Setenv("PIDFILE", pidfile)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			readPID := func() int {
				b, _ := os.ReadFile(pidfile)
				pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
				return pid
			}
			if c.cancel {
				go func() {
					for readPID() == 0 && ctx.Err() == nil {
						time.Sleep(10 * time.Millisecond)
					}
					cancel()
				}()
			}
			start := time.Now()
			err := openBrowser(ctx, "/nonexistent")
			if took := time.Since(start); took > 4*time.Second {
				t.Errorf("waited %s for the browser", took)
			}
			if (err != nil) != c.wantErr {
				t.Errorf("error %v", err)
			}
			if c.wantErr {
				return
			}
			pid := readPID()
			if pid <= 1 {
				t.Fatal("the stand-in browser did not start")
			}
			if err := syscall.Kill(pid, 0); err != nil {
				t.Errorf("the browser was stopped: %v", err)
			}
			syscall.Kill(pid, syscall.SIGKILL)
		})
	}
}

func TestWebOpensNoBrowserWhenAskedOrHeadless(t *testing.T) {
	needRuntimeBase(t)
	for _, c := range []struct {
		name    string
		noOpen  bool
		display string
	}{{"no-open", true, ":0"}, {"headless", false, ""}} {
		t.Run(c.name, func(t *testing.T) {
			old := openBrowser
			openBrowser = func(context.Context, string) error { t.Error("a browser was opened"); return nil }
			defer func() { openBrowser = old }()
			t.Setenv("DISPLAY", c.display)
			t.Setenv("WAYLAND_DISPLAY", "")
			ctx, cancel := context.WithCancel(context.Background())
			out := &syncBuf{}
			done := make(chan int, 1)
			go func() {
				done <- runUI(ctx, &Options{Command: CmdUI, Web: true, NoOpen: c.noOpen}, webConfig(t, "tui"), Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: &syncBuf{}})
			}()
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !strings.Contains(out.String(), "Ctrl-C"); time.Sleep(20 * time.Millisecond) {
			}
			if !strings.Contains(out.String(), "Gitbox for default is at") {
				t.Errorf("%q", out.String())
			}
			cancel()
			<-done
		})
	}
}

func TestLineSink(t *testing.T) {
	l := &lineSink{}
	io.WriteString(l, "gitbox: first\nsecond part")
	io.WriteString(l, "ial\n\n  \n")
	if got := strings.Join(l.take(), "|"); got != "first|second partial" {
		t.Errorf("%q", got)
	}
	io.WriteString(l, "kept\n")
	var got []string
	l.attach(func(s string) { got = append(got, s) })
	io.WriteString(l, "gitbox: live\n")
	if strings.Join(got, "|") != "kept|live" {
		t.Errorf("%q", got)
	}
}

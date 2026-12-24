//go:build !windows && integration

package test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/web"
)

// PLAN 16.2: a program in the sandbox cannot reach the web interface,
// neither directly on the host's loopback nor through the egress proxy,
// even when an allowlisted name resolves to the host's loopback (DNS
// rebinding). An allowlist cannot name localhost at all.
func TestSandboxCannotReachTheWebUI(t *testing.T) {
	srv, err := web.Listen(web.Config{RuntimeDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	defer srv.Close()
	port := strconv.Itoa(srv.Port())
	if port == "3128" {
		t.Skip("the interface drew the port the sandbox's proxy forwarder uses inside")
	}
	// The interface answers on the host, so a failure inside is the
	// sandbox's doing.
	c, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatalf("the interface is not reachable on the host: %v", err)
	}
	c.Close()
	script := `
P=` + port + `
(timeout 5 bash -c "exec 3<>/dev/tcp/127.0.0.1/$P") 2>/dev/null && echo "direct: connected" || echo "direct: failed"
(timeout 5 bash -c "exec 3<>/dev/tcp/localhost/$P") 2>/dev/null && echo "localhost: connected" || echo "localhost: failed"
probe() {
	exec 3<>/dev/tcp/127.0.0.1/3128 || { echo "no forwarder"; return; }
	printf "$1" >&3
	IFS= read -r line <&3
	echo "status: $line"
	exec 3<&-
}
probe "CONNECT 127.0.0.1:$P HTTP/1.1\r\n\r\n"
probe "CONNECT localhost:$P HTTP/1.1\r\nHost: localhost:$P\r\n\r\n"
probe "CONNECT ui.example.test:$P HTTP/1.1\r\nHost: ui.example.test:$P\r\n\r\n"
probe "GET http://127.0.0.1:$P/login HTTP/1.1\r\nHost: 127.0.0.1:$P\r\n\r\n"
`
	p, msgs, outPath := sessionParams(t, "", "/bin/bash", "-c", script)
	p.Config.Network.Allow = []string{"ui.example.test:" + port, "github.com"}
	p.EgressResolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	b, _ := os.ReadFile(outPath)
	out := string(b)
	for _, want := range []string{"direct: failed", "localhost: failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "status: HTTP/1.1 4"); n != 4 {
		t.Errorf("want the proxy to refuse all four, refused %d:\n%s", n, out)
	}
	// The allowlisted name is refused for where it leads, not for
	// being off the list.
	if !strings.Contains(msgs.String(), "egress: refused ui.example.test:"+port) || strings.Contains(msgs.String(), "ui.example.test:"+port+" is not on the egress allowlist") {
		t.Errorf("the allowlisted name was not refused for its address:\n%s", msgs)
	}
	if strings.Contains(out, "200") || strings.Contains(out, "Gitbox answers only") || strings.Contains(out, "connected") {
		t.Errorf("something reached the interface:\n%s", out)
	}
}

// PLAN 16.3: `gitbox ui --web` end to end on this computer's sandbox.
// The page's requests, made as a browser would make them, read the
// workspace and a file's changes and save a checkpoint of one chosen
// file, each in its own sandbox that is taken apart afterwards; ending
// from the page stops Gitbox and removes its private directory.
func TestWebUIThroughSandboxes(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+base+`/workspaces","profile":"standard","ui":{"experience":"advanced"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := gitboxMakes(t, filepath.Join(base, "workspaces"), "")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "t")
	git("config", "user.email", "t@example.com")
	os.WriteFile(filepath.Join(ws, "README.md"), []byte("Hello\n"), 0o600)
	git("add", "README.md")
	git("commit", "-q", "-m", "readme")
	os.WriteFile(filepath.Join(ws, "README.md"), []byte("Hello, sandbox\n"), 0o600)
	os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("hello\n"), 0o600)

	c := exec.Command(e.self, "ui", "default", "--config", cfg, "--web", "--no-open")
	c.Dir = t.TempDir()
	var out, errb syncBuffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	t.Cleanup(func() {
		if c.ProcessState == nil {
			c.Process.Kill()
			<-done
		}
	})
	addrRE := regexp.MustCompile(`at (http://127\.0\.0\.1:\d+)/ on this computer only`)
	launchRE := regexp.MustCompile(`(?m)^  (/\S+/launch\.html)$`)
	var addr, launch string
	for i := 0; i < 300 && launch == ""; i++ {
		time.Sleep(50 * time.Millisecond)
		s := out.String()
		if m := launchRE.FindStringSubmatch(s); m != nil && addrRE.MatchString(s) {
			addr, launch = addrRE.FindStringSubmatch(s)[1], m[1]
		}
	}
	if launch == "" {
		t.Fatalf("no address printed:\n%s\n%s", out.String(), errb.String())
	}
	page, _ := os.ReadFile(launch)
	tok := regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`).FindSubmatch(page)
	if tok == nil {
		t.Fatalf("no token in the launch file")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("POST", addr+"/auth", strings.NewReader(url.Values{"t": {string(tok[1])}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	res, err := client.Do(req)
	if err != nil || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %v %v", res, err)
	}
	res.Body.Close()
	cookie := res.Cookies()[0]
	var csrf string
	call := func(method, path string, body any, into any) int {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, addr+path, rd)
		req.AddCookie(cookie)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", addr)
			req.Header.Set("X-Gitbox-CSRF", csrf)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if into != nil && json.Unmarshal(b, into) != nil {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		return res.StatusCode
	}
	var sess struct{ CSRF string }
	call("GET", "/api/session", nil, &sess)
	csrf = sess.CSRF
	var st struct {
		Sandbox   string
		Blocked   []string
		Level     string
		Edit      string
		Teardowns []struct {
			What      string
			Destroyed bool
		}
	}
	if call("GET", "/api/state", nil, &st); st.Sandbox == "" || len(st.Blocked) != 0 || st.Level != "advanced" {
		t.Fatalf("state: %+v\n%s", st, errb.String())
	}
	var status struct {
		Branch string
		Files  []struct{ Path, Code, Edit string }
	}
	if code := call("GET", "/api/status", nil, &status); code != 200 || status.Branch != "main" || len(status.Files) != 2 {
		t.Fatalf("status: %d %+v\n%s", code, status, errb.String())
	}
	// The command the page shows for a file, copied into a terminal,
	// runs an editor's session on this workspace (D-070).
	if want := "gitbox edit --config " + cfg + " default"; st.Edit != want {
		t.Errorf("the page's edit command: %q, want %q", st.Edit, want)
	}
	for _, f := range status.Files {
		if f.Edit != st.Edit+" -- "+f.Path {
			t.Errorf("edit command for %s: %q", f.Path, f.Edit)
		}
	}
	ed := exec.Command("sh", "-c", status.Files[0].Edit)
	ed.Dir = t.TempDir()
	ed.Env = append(os.Environ(), "PATH="+filepath.Dir(e.self)+":"+os.Getenv("PATH"), "VISUAL=true")
	if out, err := ed.CombinedOutput(); err != nil {
		t.Errorf("the copied edit command: %v\n%s", err, out)
	}
	var diff struct{ Lines []struct{ Kind, Text string } }
	call("GET", "/api/diff?path=README.md", nil, &diff)
	found := false
	for _, l := range diff.Lines {
		found = found || (l.Kind == "add" && l.Text == "+Hello, sandbox")
	}
	if !found {
		t.Fatalf("the diff: %+v", diff)
	}
	var rv struct {
		ID, Yes string
		Input   *string
	}
	if code := call("POST", "/api/plan", map[string]any{"op": "save", "paths": []string{"README.md"}}, &rv); code != 200 || rv.ID == "" || rv.Yes != "Commit" || rv.Input == nil {
		t.Fatalf("plan: %d %+v", code, rv)
	}
	var result struct{ Lines []struct{ Kind, Text string } }
	if code := call("POST", "/api/run", map[string]string{"id": rv.ID, "text": "Saved from the web page"}, &result); code != 200 || len(result.Lines) == 0 || result.Lines[0].Kind != "ok" {
		t.Fatalf("run: %d %+v\n%s", code, result, errb.String())
	}
	if log := git("log", "-1", "--format=%s"); strings.TrimSpace(log) != "Saved from the web page" {
		t.Errorf("the checkpoint: %q", log)
	}
	if s := git("status", "--porcelain"); strings.TrimSpace(s) != "?? notes.txt" {
		t.Errorf("only the chosen file is saved: %q", s)
	}
	call("GET", "/api/state", nil, &st)
	if len(st.Teardowns) < 4 {
		t.Errorf("each read and change had its own sandbox: %+v", st.Teardowns)
	}
	for _, td := range st.Teardowns {
		if !td.Destroyed {
			t.Errorf("a sandbox was not taken apart: %+v", td)
		}
	}
	var end struct{ Ending bool }
	if code := call("POST", "/api/end", map[string]bool{"confirm": true}, &end); code != 200 || !end.Ending {
		t.Fatalf("end: %d %+v", code, end)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("gitbox ended with %v\n%s", err, errb.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("gitbox did not stop after the page ended it")
	}
	if _, err := os.Stat(filepath.Dir(launch)); !os.IsNotExist(err) {
		t.Errorf("the private directory is still there: %v", err)
	}
	if !strings.Contains(out.String(), "The web interface has stopped") {
		t.Errorf("the terminal was not told: %q", out.String())
	}
}

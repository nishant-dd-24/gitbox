//go:build !windows

package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// TestTrustedInterfaceCLI: with ui.interface cli, `gitbox --mode trusted
// PATH` says the commands are the interface and opens nothing.
func TestTrustedInterfaceCLI(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	b, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.TrimSuffix(string(b), "}")+`,"ui":{"interface":"cli"}}`), 0o600)
	var out, errb strings.Builder
	code := Main([]string{"--config", cfg, "--mode", "trusted", dir}, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
	if code != ExitOK || !strings.Contains(out.String(), "gitbox git --mode trusted") || !strings.Contains(out.String(), "status") {
		t.Fatalf("%d\n%s\n%s", code, out.String(), errb.String())
	}
	if _, err := os.Stat(filepath.Join(state, trusted.RegistryFile)); !os.IsNotExist(err) {
		t.Fatalf("the repository was opened: %v", err)
	}
}

// TestTrustedWeb: `gitbox ui --mode trusted PATH --web` opens the
// repository at the terminal (the question is asked there), holds
// Gitbox's lock while the page runs, tells the page it is a Trusted
// session, and on stopping keeps a last recovery copy, ends the journal
// cleanly and releases the lock.
func TestTrustedWeb(t *testing.T) {
	needRuntimeBase(t)
	dir, cfg, state := trustedSetup(t)
	var asked []string
	old := trustedConfirm
	trustedConfirm = func(_ Env, q string) bool { asked = append(asked, q); return true }
	defer func() { trustedConfirm = old }()
	opts, err := Parse([]string{"ui", "--config", cfg, "--mode", "trusted", dir, "--web", "--no-open"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errb := &syncBuf{}, &syncBuf{}
	done := make(chan int, 1)
	go func() { done <- runUI(ctx, opts, c, Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errb}) }()
	var launch, addr string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s := out.String()
		if m := launchLine.FindStringSubmatch(s); m != nil && addrLine.MatchString(s) {
			launch, addr = m[1], addrLine.FindStringSubmatch(s)[1]
			break
		}
	}
	if launch == "" {
		cancel()
		t.Fatalf("no way in printed: %q %q", out.String(), errb.String())
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "has not opened") {
		t.Fatalf("questions %q", asked)
	}
	if !strings.Contains(errb.String(), "local only") {
		t.Errorf("a repository with no GitHub origin was not said: %q", errb.String())
	}
	// While the page runs, Gitbox holds the repository.
	if code, _, e := runTrusted(t, "", cfg, dir, "status"); code == ExitOK || !strings.Contains(e, "another Gitbox Trusted session") {
		t.Errorf("a second session was let in: %d %q", code, e)
	}

	page, _ := os.ReadFile(launch)
	tok := regexp.MustCompile(`name="t" value="([0-9a-f]{64})"`).FindSubmatch(page)
	if tok == nil {
		t.Fatalf("no token in the launch file: %s", page)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("POST", addr+"/auth", strings.NewReader(url.Values{"t": {string(tok[1])}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	res, err := client.Do(req)
	if err != nil || res.StatusCode != 200 || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %v %v", res, err)
	}
	res.Body.Close()
	req, _ = http.NewRequest("GET", addr+"/api/state", nil)
	req.AddCookie(res.Cookies()[0])
	stRes, err := client.Do(req)
	if err != nil || stRes.StatusCode != 200 {
		t.Fatalf("state: %v %v", stRes, err)
	}
	var st struct {
		Repo    string   `json:"repo"`
		Sandbox string   `json:"sandbox"`
		Blocked []string `json:"blocked"`
		Edit    string   `json:"edit"`
		Trusted *struct {
			Path  string   `json:"path"`
			Facts []string `json:"facts"`
		} `json:"trusted"`
	}
	json.NewDecoder(stRes.Body).Decode(&st)
	stRes.Body.Close()
	if st.Repo != "app" || st.Trusted == nil || st.Trusted.Path != dir || len(st.Trusted.Facts) != len(trusted.Facts) ||
		len(st.Blocked) != 0 || st.Edit != "" || !strings.Contains(st.Sandbox, "not uploaded or fetched") {
		t.Fatalf("state: %+v", st)
	}

	// Another program writes a file: the page is told (D-074).
	req, _ = http.NewRequest("GET", addr+"/api/events", nil)
	req.AddCookie(res.Cookies()[0])
	evRes, err := client.Do(req)
	if err != nil || evRes.StatusCode != 200 {
		t.Fatalf("events: %v %v", evRes, err)
	}
	// The first look tells the page once whatever happened; only a
	// notice after the write counts.
	told := make(chan time.Time, 8)
	go func() {
		sc := bufio.NewScanner(evRes.Body)
		for sc.Scan() {
			if sc.Text() == "event: changed" {
				told <- time.Now()
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	wrote := time.Now()
	os.WriteFile(filepath.Join(dir, "made-by-editor.txt"), []byte("x\n"), 0o644)
	for deadline := time.After(10 * time.Second); ; {
		select {
		case at := <-told:
			if at.Before(wrote) {
				continue
			}
		case <-deadline:
			t.Fatal("the page was not told of the new file")
		}
		break
	}
	evRes.Body.Close()

	cancel()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Errorf("exit %d: %q %q", code, out.String(), errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
	// The lock is released and the journal ended cleanly.
	if code, _, e := runTrusted(t, "", cfg, dir, "status"); code != ExitOK {
		t.Errorf("after the page stopped: %d %q", code, e)
	}
	if left, err := recovery.ScanJournals(state); err != nil || len(left) != 0 {
		t.Errorf("journals left: %v %v", left, err)
	}
}

// TestTrustedTUI: `gitbox --mode trusted PATH` with ui.interface tui
// opens the terminal interface on the user's own repository, with the
// mode on screen and the three statements in the Inspector; quitting
// ends the session cleanly.
func TestTrustedTUI(t *testing.T) {
	dir, cfg, state := trustedSetup(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer master.Close()
	defer slave.Close()
	pty.SetSize(slave.Fd(), pty.Size{Rows: 40, Cols: 120})
	b, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.TrimSuffix(string(b), "}")+`,"ui":{"experience":"beginner","interface":"tui","explanations":true}}`), 0o600)
	old := trustedConfirm
	trustedConfirm = func(Env, string) bool { return true }
	defer func() { trustedConfirm = old }()

	var screen syncBuf
	go io.Copy(&screen, master)
	var errb syncBuf
	done := make(chan int, 1)
	go func() {
		done <- Main([]string{"--config", cfg, "--mode", "trusted", dir}, Env{Stdin: slave, Stdout: slave, Stderr: &errb})
	}()
	wait := func(what string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !strings.Contains(screen.String(), what); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no %q on screen:\n%q\n%s", what, screen.String(), errb.String())
			}
		}
	}
	wait("TRUSTED MODE")
	// Another program writes a file: the screen shows it within a few
	// seconds, with no key pressed (D-074).
	wait("No changes since the last checkpoint")
	os.WriteFile(filepath.Join(dir, "made-by-editor.txt"), []byte("x\n"), 0o644)
	wait("made-by-editor.txt")
	master.Write([]byte("3"))
	wait("Trusted Mode, on")
	wait("Your editor, build tools")
	master.Write([]byte("q"))
	select {
	case code := <-done:
		if code != ExitOK {
			t.Errorf("exit %d: %s", code, errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the interface did not quit")
	}
	if left, err := recovery.ScanJournals(state); err != nil || len(left) != 0 {
		t.Errorf("journals left: %v %v", left, err)
	}
}

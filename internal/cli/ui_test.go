//go:build !windows

package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/pty"
	"github.com/nishant-dd-24/gitbox/internal/tui"
)

func TestParseUI(t *testing.T) {
	o, err := Parse([]string{"ui", "octo/hello", "--config=/tmp/c.json", "--profile", "standard", "--log-file", "/tmp/l"})
	if err != nil || o.Command != CmdUI || o.Repo != "octo/hello" || o.ConfigPath != "/tmp/c.json" || o.Profile != "standard" || o.LogFile != "/tmp/l" {
		t.Fatalf("%+v %v", o, err)
	}
	if o, err := Parse([]string{"ui", "default"}); err != nil || o.Repo != "" {
		t.Errorf("default: %+v %v", o, err)
	}
	if o, err := Parse([]string{"ui", "default", "--web", "--ui-port=8765", "--no-open"}); err != nil || !o.Web || o.UIPort != 8765 || !o.NoOpen {
		t.Errorf("web: %+v %v", o, err)
	}
	if CmdUI.String() != "ui" {
		t.Errorf("CmdUI is %q", CmdUI)
	}
	for _, bad := range [][]string{
		{"ui"}, {"ui", "a/b", "c/d"}, {"ui", "a/b", "--profile", "loose"}, {"ui", "a/b", "--yes"}, {"ui", "a/b", "--config"},
		{"ui", "a/b", "--ui-port", "8080"}, {"ui", "a/b", "--no-open"}, {"ui", "a/b", "--web", "--ui-port", "0"},
		{"ui", "a/b", "--web", "--ui-port", "65536"}, {"ui", "a/b", "--web", "--ui-port", "http"}, {"ui", "a/b", "--web", "--ui-port"},
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if !strings.Contains(Usage, "ui OWNER/REPO|default") {
		t.Error("usage does not list ui")
	}
}

func TestUIFollowsTheConfiguredInterface(t *testing.T) {
	dir := t.TempDir()
	run := func(iface string) (int, string, string) {
		path := filepath.Join(dir, iface+".json")
		cfg := `{"profile":"standard","ui":{"interface":"` + iface + `","explanations":true}}`
		if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errb bytes.Buffer
		code := Main([]string{"ui", "octo/hello", "--config", path}, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	if code, out, _ := run("cli"); code != ExitOK || !strings.Contains(out, "'gitbox --help' lists them") {
		t.Errorf("cli: %d %q", code, out)
	}
	// Not on a terminal, tui and auto refuse before any session starts.
	for _, iface := range []string{"tui", "auto"} {
		if code, _, errs := run(iface); code != ExitUsage || !strings.Contains(errs, "needs a terminal") {
			t.Errorf("%s: %d %q", iface, code, errs)
		}
	}
}

func TestReplayNotes(t *testing.T) {
	n := &tui.Notes{}
	sayf(n, "gitbox: NOT ENFORCED in this session: memory\n")
	var errb bytes.Buffer
	replayNotes(n, Env{Stderr: &errb})
	if errb.String() != "gitbox: NOT ENFORCED in this session: memory\n" {
		t.Errorf("replayed %q", errb.String())
	}
}

// Every command the TUI tells the user to run is one this CLI accepts.
func TestTUICommandsParse(t *testing.T) {
	ids := []string{"activity"}
	for _, o := range app.Operations() {
		ids = append(ids, o.ID)
	}
	for _, id := range ids {
		line := tui.CommandFor(id, "octo/hello")
		args := strings.Fields(strings.TrimPrefix(line, "gitbox "))
		fill := map[string]string{"ID": "20260101T000000Z-abcdef", "NAME": "topic", "BRANCH": "topic",
			"CHECKPOINT": "HEAD~1", "TEXT": "message", "FILE": "a.txt", "N": "1", "mine|theirs|both|edited": "mine"}
		for i, a := range args {
			if v, ok := fill[a]; ok {
				args[i] = v
			} else if strings.ToUpper(a) == a && strings.Trim(a, "-|") != "" && !strings.ContainsAny(a, "/") {
				t.Errorf("%s: %q has a placeholder %q this test does not fill", id, line, a)
			}
		}
		o, err := Parse(args)
		if err != nil {
			t.Errorf("%s: %q does not parse: %v", id, line, err)
			continue
		}
		if o.Command == CmdRun || o.Command == CmdHelp {
			t.Errorf("%s: %q is not a command", id, line)
		}
	}
}

// When no sandbox can start, gitbox ui shows the preflight gate, starts
// nothing, and prints the cause again once the terminal is given back.
func TestUIPreflightGate(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer master.Close()
	defer slave.Close()
	pty.SetSize(slave.Fd(), pty.Size{Rows: 24, Cols: 80})
	old := registryFunc
	registryFunc = func(*hostcheck.Facts, *config.Config) backend.Registry { return backend.Registry{} }
	defer func() { registryFunc = old }()
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{"profile":"standard","ui":{"experience":"beginner","interface":"tui","explanations":true}}`), 0o600)

	var screen syncBuf
	go io.Copy(&screen, master)
	var errb bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- Main([]string{"ui", "octo/hello", "--config", path}, Env{Stdin: slave, Stdout: slave, Stderr: &errb})
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(screen.String(), "does not fall back to a weaker profile") {
		if time.Now().After(deadline) {
			t.Fatalf("no gate:\n%q", screen.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(screen.String(), "cannot start a sandbox on this computer") {
		t.Errorf("gate lacks its heading:\n%q", screen.String())
	}
	master.Write([]byte("q"))
	select {
	case code := <-done:
		if code == ExitOK {
			t.Error("a blocked start exited 0")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("gitbox ui did not quit")
	}
	if !strings.Contains(errb.String(), "gitbox: ") {
		t.Errorf("the cause was not printed again: %q", errb.String())
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

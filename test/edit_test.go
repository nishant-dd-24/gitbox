//go:build !windows && integration

package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// `gitbox edit` runs the editor in a session's sandbox, on the
// workspace, with the path as one word (D-070).
func TestEditRunsTheEditorInTheSandbox(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	// The "editor" writes where it ran into the file it was given, and
	// says LEAK if it can see the host's configuration file.
	script := `[ -e "$1/c.json" ] && echo LEAK >> "$2"; printf 'edited in %s\n' "$(pwd)" >> "$2"`
	conf := map[string]any{
		"workspace_root": base + "/workspaces",
		"profile":        "standard",
		"editor":         []string{"/bin/sh", "-c", script, "editor", base},
	}
	b, _ := json.Marshal(conf)
	cfg := filepath.Join(base, "c.json")
	if err := os.WriteFile(cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "workspaces", "default") // the first session makes it

	run := func(env []string, args ...string) (int, string) {
		t.Helper()
		c := exec.Command(e.self, append([]string{args[0], "--config", cfg}, args[1:]...)...)
		c.Dir = t.TempDir()
		c.Env = append(os.Environ(), env...)
		devnull, _ := os.Open(os.DevNull)
		defer devnull.Close()
		c.Stdin = devnull
		var out syncBuffer
		c.Stdout, c.Stderr = &out, &out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.Wait() }()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			c.Process.Kill()
			<-done
			t.Fatalf("gitbox %v did not end:\n%s", args, out.String())
		}
		return c.ProcessState.ExitCode(), out.String()
	}

	if code, out := run(nil, "edit", "default", "notes.txt"); code != 0 {
		t.Fatalf("edit: exit %d\n%s", code, out)
	}
	got, _ := os.ReadFile(filepath.Join(ws, "notes.txt"))
	if string(got) != "edited in /workspace\n" {
		t.Errorf("notes.txt after the editor: %q", got)
	}
	if code, out := run(nil, "edit", "default", "--", "-dash.txt"); code != 0 {
		t.Fatalf("edit -dash.txt: exit %d\n%s", code, out)
	}
	if got, err := os.ReadFile(filepath.Join(ws, "-dash.txt")); err != nil || !strings.Contains(string(got), "edited in /workspace") {
		t.Errorf("-dash.txt: %q %v", got, err)
	}
	if code, out := run(nil, "edit", "default", "../c.json"); code == 0 || !strings.Contains(out, "leaves the workspace") {
		t.Errorf("a path outside the workspace: exit %d\n%s", code, out)
	}

	// Without the editor key, $VISUAL comes first, looked up inside the
	// sandbox: false runs and fails, so its exit status comes back.
	delete(conf, "editor")
	b, _ = json.Marshal(conf)
	os.WriteFile(cfg, b, 0o600)
	if code, out := run([]string{"VISUAL=false", "EDITOR=true"}, "edit", "default", "notes.txt"); code != 1 {
		t.Errorf("VISUAL=false: exit %d, want 1\n%s", code, out)
	}
}

// A real editor, vim, on a real terminal through `gitbox edit`: keys
// typed on the host's terminal reach it in the sandbox, and what it
// writes lands in the workspace (D-070).
func TestEditWithVimOnATerminal(t *testing.T) {
	e := setup(t)
	if _, err := exec.LookPath("vim"); err != nil {
		t.Skip("no vim here")
	}
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	b, _ := json.Marshal(map[string]any{
		"workspace_root": base + "/workspaces", "profile": "standard",
		"editor": []string{"vim", "-u", "NONE", "-i", "NONE", "-N", "-n"},
	})
	if err := os.WriteFile(cfg, b, 0o600); err != nil {
		t.Fatal(err)
	}
	ws := gitboxMakes(t, filepath.Join(base, "workspaces"), "")
	os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("hello\n"), 0o600)

	h := newHostTerminal(t)
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 24, Cols: 80})
	c := exec.Command(e.self, "edit", "--config", cfg, "default", "notes.txt")
	c.Dir = t.TempDir()
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	c.Stdin, c.Stdout, c.Stderr = h.slave, h.slave, h.slave
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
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
	h.waitFor(t, "notes.txt")
	h.master.Write([]byte("A, from vim\x1b:wq\r"))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("gitbox edit: %v\n%q", err, h.out.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("vim did not end:\n%q", h.out.String())
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "notes.txt")); string(got) != "hello, from vim\n" {
		t.Errorf("notes.txt: %q", got)
	}
}

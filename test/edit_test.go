//go:build integration

package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

//go:build !windows && integration

package test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/pty"
)

// `gitbox ui` in a real terminal: it asks the level at first start and
// saves it, reads the workspace and a file's changes through sandboxes,
// saves a checkpoint and makes a branch after a yes, writes no log file
// of its own, and gives the terminal back when it quits (PLAN 15.1-15.3,
// D-066).
func TestUIInATerminal(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+base+`/workspaces","profile":"standard"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := gitboxMakes(t, filepath.Join(base, "workspaces"), "")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"},
		{"commit", "-q", "--allow-empty", "-m", "first"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(ws, "README.md"), []byte("Hello\n"), 0o600)
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "readme"}} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(ws, "README.md"), []byte("Hello, sandbox\n"), 0o600)
	os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("hello\n"), 0o600)

	h := newHostTerminal(t)
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 24, Cols: 80})
	cwd := t.TempDir()
	c := exec.Command(e.self, "ui", "default", "--config", cfg)
	c.Dir = cwd
	c.Env = append(os.Environ(), "TERM=xterm-256color", "TEA_DEBUG=1", "TEA_TRACE="+filepath.Join(cwd, "trace.log"))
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

	h.waitFor(t, "\x1b[?1049h") // the alternate screen
	h.waitFor(t, "How much should Gitbox show?")
	h.master.Write([]byte("2"))
	h.waitFor(t, "level advanced")
	h.waitFor(t, "notes.txt")
	h.waitFor(t, "README.md")
	// The diff of the first file, read through another sandbox.
	h.master.Write([]byte("\r"))
	h.waitFor(t, "+Hello, sandbox")
	// A checkpoint of both files, with the suggested description, then a
	// new branch: each a change in its own sandbox, after a yes.
	h.master.Write([]byte("h"))
	h.master.Write([]byte("c"))
	h.waitFor(t, "Description:")
	h.master.Write([]byte("\r"))
	h.waitFor(t, "Saved checkpoint")
	h.master.Write([]byte("\r"))
	h.master.Write([]byte("b"))
	h.waitFor(t, "(you are here)")
	h.master.Write([]byte("ntopic\r"))
	h.waitFor(t, "Now on the new branch")
	h.master.Write([]byte("\r"))
	// A change discarded after a review, then the branch deleted from
	// main: each after a yes, the first with a recovery snapshot.
	os.WriteFile(filepath.Join(ws, "README.md"), []byte("Hello, mistake\n"), 0o600)
	h.master.Write([]byte("x"))
	h.waitFor(t, "Press y to discard these changes")
	h.master.Write([]byte("y"))
	h.waitFor(t, "Discarded the changes to 1 file.")
	h.master.Write([]byte("\r"))
	h.master.Write([]byte("b"))
	h.waitFor(t, "topic (you are here)")
	h.master.Write([]byte("\r"))
	h.waitFor(t, "Now on main")
	h.master.Write([]byte("\r"))
	// The list was shown before, so wait for it to be read again.
	seen := strings.Count(h.out.String(), "main (you are here)")
	h.master.Write([]byte("b"))
	waitForMore(t, h, "main (you are here)", seen)
	h.master.Write([]byte("jd"))
	h.waitFor(t, "Delete topic on this computer?")
	h.master.Write([]byte("y"))
	h.waitFor(t, "Deleted topic.")
	h.master.Write([]byte("\r"))
	// The snapshot the discard took first.
	h.master.Write([]byte("R"))
	h.waitFor(t, "Recovery snapshots")
	h.waitFor(t, "taken before a Git operation")
	h.master.Write([]byte("R"))
	// The activity: the checkpoints, and the changes as Gitbox recorded
	// them.
	h.master.Write([]byte("2"))
	h.waitFor(t, "Checkpoints on main")
	h.waitFor(t, "Started the work area topic.")
	h.waitFor(t, "Discarded changes since the last checkpoint.")
	h.waitFor(t, "Deleted the work area topic on this computer.")
	// The Inspector: how the last sandbox was taken apart, as the session
	// reported it, and what the profile enforces here.
	h.master.Write([]byte("3"))
	h.waitFor(t, "Each Git operation runs in its own sandbox")
	h.waitFor(t, "was taken apart and each step")
	h.waitFor(t, "Protections")
	h.master.Write([]byte("q"))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("gitbox ui: %v\n%q", err, h.out.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("gitbox ui did not quit:\n%q", h.out.String())
	}
	h.waitFor(t, "\x1b[?1049l") // the terminal given back

	b, err := os.ReadFile(cfg)
	if err != nil || !strings.Contains(string(b), `"experience": "advanced"`) {
		t.Errorf("level not saved: %v %s", err, b)
	}
	for args, want := range map[string]string{"log -1 --format=%s main": "Update 2 files", "branch --show-current": "main", "branch --list topic": "", "status --porcelain": "", "show HEAD:README.md": "Hello, sandbox"} {
		out, err := exec.Command("git", append([]string{"-C", ws}, strings.Fields(args)...)...).Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("git %s: %q %v, want %q", args, out, err, want)
		}
	}
	if ents, _ := os.ReadDir(cwd); len(ents) != 0 {
		t.Errorf("gitbox ui left files in its working directory: %v", ents)
	}
	if mode, err := pty.GetMode(h.slave.Fd()); err != nil || mode.Lflag&syscall.ICANON == 0 {
		t.Errorf("terminal left in raw mode: %v", err)
	}
}

// waitForMore waits until the terminal has shown s more than n times.
func waitForMore(t *testing.T, h *hostTerminal, s string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(h.out.String(), s) <= n {
		if time.Now().After(deadline) {
			t.Fatalf("terminal never showed %q again:\n%q", s, h.out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestUIAtThreeSizes starts the real binary at 80×24, 120×40 and 200×60,
// and once grows the terminal while it runs (PLAN 15.6).
func TestUIAtThreeSizes(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+base+`/workspaces","profile":"standard","ui":{"experience":"advanced"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := gitboxMakes(t, filepath.Join(base, "workspaces"), "")
	long := "services/payments-reconciliation/internal/adapters/razorpay/settlement_batches/2027/q1"
	os.MkdirAll(filepath.Join(ws, long), 0o700)
	gen := filepath.Join(ws, long, "batch_007_report_generator.go")
	os.WriteFile(gen, []byte("package q1\n"), 0o600)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"},
		{"add", "."}, {"commit", "-q", "-m", "first"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(gen, []byte("package q1\n\n// changed\n"), 0o600)

	for _, sz := range []pty.Size{{Rows: 24, Cols: 80}, {Rows: 40, Cols: 120}, {Rows: 60, Cols: 200}} {
		t.Run(fmt.Sprintf("%dx%d", sz.Cols, sz.Rows), func(t *testing.T) {
			h := newHostTerminal(t)
			pty.SetSize(h.slave.Fd(), sz)
			c := exec.Command(e.self, "ui", "default", "--config", cfg)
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
			h.waitFor(t, "level advanced")
			// The long path keeps its file name at every width.
			h.waitFor(t, "batch_007_report_generator.go")
			h.master.Write([]byte("3"))
			h.waitFor(t, "Each Git operation runs in its own sandbox")
			if sz.Cols == 80 {
				// Grown while it runs, it draws for the new size: help's
				// longest line no longer wraps.
				pty.SetSize(h.slave.Fd(), pty.Size{Rows: 60, Cols: 200})
				h.master.Write([]byte("?"))
				h.waitFor(t, "d to delete (or page up in changes)")
				h.master.Write([]byte("\x1b"))
				// A lone escape is told from the start of a key's
				// sequence by the pause after it.
				time.Sleep(300 * time.Millisecond)
			}
			h.master.Write([]byte("q"))
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("gitbox ui: %v\n%q", err, h.out.String())
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("gitbox ui did not quit:\n%q", h.out.String())
			}
		})
	}
}

// TestUIEditKey: e in the real TUI hands the terminal to the configured
// editor in its own sandboxed session, then takes it back and reads the
// workspace again (D-070).
func TestUIEditKey(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := filepath.Join(base, "c.json")
	script := `[ -e made-by-editor.txt ] && exit 3; printf 'edited in %s\n' "$PWD" >> "$1"; : > made-by-editor.txt`
	conf := fmt.Sprintf(`{"workspace_root":%q,"profile":"standard","ui":{"experience":"advanced"},"editor":["/bin/sh","-c",%q,"editor"]}`, base+"/workspaces", script)
	if err := os.WriteFile(cfg, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	// The workspace is made by a first session, as Gitbox makes it.
	ws := filepath.Join(base, "workspaces", "default")
	first := exec.Command(e.self, "--config", cfg, "--", "sh", "-c",
		"git init -q -b main && git -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m first && printf 'hello\\n' > notes.txt")
	first.Dir = t.TempDir()
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("first session: %v\n%s", err, out)
	}

	h := newHostTerminal(t)
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 24, Cols: 80})
	c := exec.Command(e.self, "ui", "default", "--config", cfg)
	c.Dir = t.TempDir()
	c.Env = append(os.Environ(), "TERM=xterm-256color", "VISUAL=false")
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
	screens := strings.Count(h.out.String(), "\x1b[?1049h")
	h.master.Write([]byte("e"))
	// The terminal is given back for the editor, then taken again, and
	// the file the editor made is read.
	waitForMore(t, h, "\x1b[?1049h", screens)
	h.waitFor(t, "made-by-editor.txt")
	b, err := os.ReadFile(filepath.Join(ws, "notes.txt"))
	if err != nil || string(b) != "hello\nedited in /workspace\n" {
		t.Errorf("notes.txt: %q %v", b, err)
	}
	// An editor that fails: the screen comes back and says how it ended.
	screens = strings.Count(h.out.String(), "\x1b[?1049h")
	h.master.Write([]byte("e"))
	waitForMore(t, h, "\x1b[?1049h", screens)
	h.waitFor(t, "The editor's session ended with status 3.")
	h.master.Write([]byte("q"))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("gitbox ui: %v\n%q", err, h.out.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("gitbox ui did not quit:\n%q", h.out.String())
	}
}

// In Trusted Mode, what the network step says of the sign-in goes into the
// terminal interface and not over it, and is said again at the end. Found
// on github.com.
func TestTrustedUISignIn(t *testing.T) {
	e := setup(t)
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg, dir := filepath.Join(base, "c.json"), filepath.Join(base, "app")
	// No client ID, so the step says that there is no sign-in; and a proxy
	// that is not there, so it reaches nobody.
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+base+`/workspaces","profile":"standard","network":{"upstream_proxy":"http://127.0.0.1:1"},"ui":{"experience":"beginner","interface":"tui"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", dir, "remote", "add", "origin", "https://github.com/octo/hello"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	h := newHostTerminal(t)
	pty.SetSize(h.slave.Fd(), pty.Size{Rows: 30, Cols: 120})
	var said syncBuffer
	c := exec.Command(e.self, "ui", "--config", cfg, "--mode", "trusted", dir)
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	c.Stdin, c.Stdout, c.Stderr = h.slave, h.slave, &said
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
	h.master.Write([]byte("y\r"))
	h.waitFor(t, "TRUSTED MODE")
	const says = "sign-in is not configured"
	h.master.Write([]byte("g"))
	h.waitFor(t, says)
	if strings.Contains(said.String(), says) {
		t.Errorf("written over the interface: %s", said.String())
	}
	h.master.Write([]byte("\x03"))
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the interface did not quit")
	}
	if !strings.Contains(said.String(), says) {
		t.Errorf("not said again at the end: %s", said.String())
	}
}

//go:build !windows

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/config"
)

func TestParseActivity(t *testing.T) {
	o, err := Parse([]string{"activity", "octo/notes", "--limit", "5"})
	if err != nil || o.Command != CmdActivity || o.Repo != "octo/notes" || o.ActivityLimit != 5 {
		t.Fatalf("%+v %v", o, err)
	}
	if o, err = Parse([]string{"activity", "default", "--config=/tmp/c.json"}); err != nil || o.Repo != "default" || o.ConfigPath != "/tmp/c.json" {
		t.Fatalf("%+v %v", o, err)
	}
	for _, bad := range [][]string{
		{"activity"}, {"activity", "a/b", "c/d"}, {"activity", "a/b", "--limit", "0"},
		{"activity", "a/b", "--limit", "x"}, {"activity", "a/b", "--limit=5000"}, {"activity", "a/b", "--yes"},
		{"activity", "a/b", "--limit"},
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestActivityCommand(t *testing.T) {
	base := t.TempDir()
	os.Chmod(base, 0o700)
	cfg := config.Default()
	cfg.WorkspaceRoot = filepath.Join(base, "workspaces")
	run := func(repo string, limit int) (int, string, string) {
		var out, errb bytes.Buffer
		code := runActivity(&Options{Command: CmdActivity, Repo: repo, ActivityLimit: limit}, cfg, Env{Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	code, out, _ := run("octo/notes", 0)
	if code != ExitOK || !strings.Contains(out, "Nothing recorded yet for octo/notes") {
		t.Fatalf("%d %q", code, out)
	}
	if _, err := os.Lstat(filepath.Join(base, "state")); !os.IsNotExist(err) {
		t.Fatal("reading an empty history created state")
	}
	if code, _, errs := run("not a repo", 0); code != ExitFailure || errs == "" {
		t.Fatalf("bad workspace: %d %q", code, errs)
	}

	l := openActivity(cfg, "octo/notes", Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	if l == nil {
		t.Fatal("no history")
	}
	at := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	add := func(e activity.Entry) {
		t.Helper()
		if err := l.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	add(activity.Entry{Time: at, Op: "save", Summary: "Saved a checkpoint.", Branch: "main\x1b[31m", Files: []string{"a.txt"},
		Where: activity.Local, Reversible: activity.Reversible, Undo: "Undo its changes with revert."})
	add(activity.Entry{Time: at.Add(time.Minute), Op: "upload", Summary: "Uploaded main to GitHub.", Branch: "main",
		Where: activity.GitHub, Reversible: activity.No, Undo: "Others may already have it."})
	add(activity.Entry{Time: at.Add(2 * time.Minute), Op: "combine", Summary: "Combining idea stopped at conflicts in 1 file.",
		Where: activity.Local, Reversible: activity.Reversible, Stopped: true, Files: []string{"b.txt"}})
	f, _ := os.OpenFile(l.Path(), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("not json\n")
	f.Close()

	code, out, errs := run("octo/notes", 0)
	if code != ExitOK || strings.ContainsRune(out, 0x1b) {
		t.Fatalf("%d %q", code, out)
	}
	for _, want := range []string{
		"What Gitbox changed in octo/notes, newest first",
		"stopped part-way, still in progress", "reached GitHub", "cannot be fully undone",
		"Why not: Others may already have it.", "on this computer only", "can be undone",
		"Files: a.txt", "Undo: Undo its changes with revert.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Index(out, "Combining") > strings.Index(out, "Saved") {
		t.Errorf("not newest first:\n%s", out)
	}
	if !strings.Contains(errs, "1 entry in the history could not be read") {
		t.Errorf("damaged line not reported: %q", errs)
	}
	for _, line := range strings.Split(out, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("line over 80 columns: %q", line)
		}
	}
	if _, out, _ = run("octo/notes", 1); strings.Contains(out, "Saved") || !strings.Contains(out, "Combining") {
		t.Errorf("limit 1:\n%s", out)
	}
	// Each workspace has its own history.
	if _, out, _ = run("octo/other", 0); !strings.Contains(out, "Nothing recorded yet") {
		t.Errorf("other workspace:\n%s", out)
	}
}

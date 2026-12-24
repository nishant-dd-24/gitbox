//go:build !windows && integration

package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// gitbox --check reports the same checks, results and requirements at
// every experience level (PLAN 14.5, D-024).
func TestLevelChangesNoCheck(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	nsID := regexp.MustCompile(`\[\d+\]`)
	run := func(level string) (string, int) {
		t.Helper()
		cfg := filepath.Join(dir, level+".json")
		body := `{"workspace_root":"` + dir + `/workspaces","ui":{"experience":"` + level + `"}}`
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command(e.self, "--check", "--config", cfg).CombinedOutput()
		code := 0
		if c := exec.Command(e.self, "--check", "--config", cfg); c.Run() != nil {
			code = c.ProcessState.ExitCode()
		}
		return nsID.ReplaceAllString(string(out), "[N]"), code
	}
	want, wantCode := run("beginner")
	for _, level := range []string{"advanced", "expert"} {
		if got, code := run(level); got != want || code != wantCode {
			t.Errorf("--check at %s differs from beginner (exit %d, %d):\n%s\n---\n%s", level, code, wantCode, got, want)
		}
	}
}

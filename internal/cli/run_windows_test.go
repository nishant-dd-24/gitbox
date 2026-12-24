package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every command that Windows does not have yet says so and leaves no
// trace, whatever its options.
func TestCommandsNotOnWindowsYet(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"APPDATA", "LOCALAPPDATA", "USERPROFILE", "TEMP", "TMP"} {
		t.Setenv(v, home)
	}
	broken := filepath.Join(home, "broken.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--check"}, {"--cleanup"}, {"--panic"}, {"--config", broken, "--check"},
		{"--apparmor-profile"}, {"recover", "upload", "20261224-000000-0000000000000000"},
	} {
		var out, errb bytes.Buffer
		code := Main(args, Env{Stdin: strings.NewReader("yes\n"), Stdout: &out, Stderr: &errb})
		if code != ExitNotBuiltYet || out.Len() != 0 || !strings.Contains(errb.String(), "not available on Windows yet; nothing was started or changed") {
			t.Errorf("%q: exit %d, out %q, err %q", args, code, out.String(), errb.String())
		}
	}
	// What Windows has, for a project that is not here, and Linux' modes.
	for _, c := range []struct{ args, want string }{
		{"git o/r save -m x", "not on this PC"},
		{"activity o/r", "not on this PC"}, {"--destroy o/r", "not on this PC"}, {"recover list o/r", "not on this PC"}, {`C:\nowhere`, "not a project of Gitbox's"},
		{"--mode trusted ./repo", "Trusted Mode is only on Linux"}, {"--mode isolated o/r", "Isolated Mode is only on Linux"},
	} {
		var out, errb bytes.Buffer
		if code := Main(strings.Fields(c.args), Env{Stdin: strings.NewReader("yes\n"), Stdout: &out, Stderr: &errb}); code != ExitGitbox || out.Len() != 0 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%q: exit %d, out %q, err %q", c.args, code, out.String(), errb.String())
		}
	}
	left, err := os.ReadDir(home)
	if err != nil || len(left) != 1 {
		t.Errorf("something was written: %v %v", left, err)
	}
}

func TestUsageSaysWhatWorksOnWindows(t *testing.T) {
	var out bytes.Buffer
	if code := Main([]string{"--help"}, Env{Stdout: &out}); code != ExitOK || !strings.HasPrefix(out.String(), "Gitbox saves the versions of a project") {
		t.Errorf("exit %d: %.80q", code, out.String())
	}
	for _, w := range []string{"not finished", "sandbox", "Linux", "bwrap"} {
		if strings.Contains(out.String(), w) {
			t.Errorf("the help of Windows says %q", w)
		}
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if len(l) > 90 {
			t.Errorf("too wide for a window: %q", l)
		}
	}
}

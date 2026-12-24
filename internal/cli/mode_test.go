package cli

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

// asOnLinux checks the command line as Linux reads it, on every system.
func asOnLinux(t *testing.T) {
	old := defaultMode
	defaultMode = ModeIsolated
	t.Cleanup(func() { defaultMode = old })
}

func TestParseModeValid(t *testing.T) {
	asOnLinux(t)
	cases := []struct {
		args             []string
		cmd              Command
		mode, path, repo string
		every            bool
	}{
		{[]string{"octo/repo"}, CmdRun, "", "", "octo/repo", false},
		{[]string{"--mode", "isolated", "octo/repo"}, CmdRun, "isolated", "", "octo/repo", false},
		{[]string{"--mode=isolated"}, CmdRun, "isolated", "", "", false},
		{[]string{"--mode", "trusted", "./code"}, CmdRun, "trusted", "./code", "", false},
		{[]string{"~/code/app", "--mode=trusted", "--sign-in-every-time"}, CmdRun, "trusted", "~/code/app", "", true},
		{[]string{"--mode", "trusted", "--mode", "trusted", "/srv/app"}, CmdRun, "trusted", "/srv/app", "", false},
		{[]string{"--mode", "trusted", "."}, CmdRun, "trusted", ".", "", false},
		{[]string{"ui", "--mode", "trusted", "../app", "--web"}, CmdUI, "trusted", "../app", "", false},
		{[]string{"git", "--mode", "trusted", "/srv/app", "status"}, CmdGit, "trusted", "/srv/app", "", false},
		{[]string{"git", "/srv/app", "save", "--mode", "trusted", "-m", "x", "--", "--mode"}, CmdGit, "trusted", "/srv/app", "", false},
		{[]string{"activity", "--mode", "trusted", "/srv/app"}, CmdActivity, "trusted", "/srv/app", "", false},
		{[]string{"recover", "list", "--mode", "trusted", "/srv/app"}, CmdRecover, "trusted", "/srv/app", "", false},
		{[]string{"--sign-in-every-time", "--mode", "trusted", "/srv/app"}, CmdRun, "trusted", "/srv/app", "", true},
		// After --, the words are the command's, never Gitbox's options.
		{[]string{"octo/repo", "--", "tool", "--mode", "trusted"}, CmdRun, "", "", "octo/repo", false},
	}
	for _, c := range cases {
		o, err := Parse(c.args)
		if err != nil {
			t.Errorf("%q: %v", c.args, err)
			continue
		}
		if o.Command != c.cmd || o.Mode != c.mode || o.TrustedPath != c.path || o.Repo != c.repo || o.SignInEveryTime != c.every {
			t.Errorf("%q: got cmd %v mode %q path %q repo %q every %v", c.args, o.Command, o.Mode, o.TrustedPath, o.Repo, o.SignInEveryTime)
		}
	}
	o, _ := Parse([]string{"git", "/srv/app", "save", "--mode", "trusted", "--", "--mode"})
	if len(o.Git.Paths) != 1 || o.Git.Paths[0] != "--mode" {
		t.Errorf("a file named --mode after -- was taken as an option: %q", o.Git.Paths)
	}
	if got := (&Options{}).ModeName(); got != ModeIsolated {
		t.Errorf("default mode %q, want isolated", got)
	}
}

func TestParseModeInvalid(t *testing.T) {
	asOnLinux(t)
	cases := []struct {
		args []string
		want string // a phrase the refusal must hold
	}{
		{[]string{"./code"}, "--mode trusted"},
		{[]string{"/srv/app"}, "--mode trusted"},
		{[]string{"~/app"}, "--mode trusted"},
		{[]string{"--mode", "isolated", "/srv/app"}, "--mode trusted"},
		{[]string{"git", "/srv/app", "status"}, "--mode trusted"},
		{[]string{"ui", "./app"}, "--mode trusted"},
		{[]string{"activity", "../app"}, "--mode trusted"},
		{[]string{"recover", "list", "/srv/app"}, "--mode trusted"},
		{[]string{"--mode", "trusted", "octo/repo"}, "OWNER/REPO"},
		{[]string{"git", "--mode", "trusted", "octo/repo", "status"}, "OWNER/REPO"},
		{[]string{"--mode", "trusted", "src"}, "not written as a path"},
		{[]string{"--mode", "trusted"}, "needs the path"},
		{[]string{"git", "--mode", "trusted", "default", "status"}, "needs the path"},
		{[]string{"ui", "--mode", "trusted", "default"}, "needs the path"},
		{[]string{"--mode"}, "needs a value"},
		{[]string{"--mode", "--docker"}, "needs a value"},
		{[]string{"--mode", "sandboxed"}, "unknown mode"},
		{[]string{"--mode="}, "unknown mode"},
		{[]string{"--mode", "trusted", "--mode", "isolated", "/a"}, "conflicts"},
		{[]string{"--sign-in-every-time", "octo/repo"}, "only applies with --mode trusted"},
		{[]string{"--mode", "isolated", "--sign-in-every-time"}, "only applies with --mode trusted"},
		{[]string{"--sign-in-every-time=yes", "--mode", "trusted", "/a"}, "does not take a value"},
		{[]string{"edit", "--mode", "trusted", "/a", "x.go"}, "Isolated Mode only"},
		{[]string{"edit", "./x.go"}, "needs a workspace first"},
		{[]string{"--mode", "trusted", "/a", "--", "make"}, "no shell"},
		{[]string{"--mode", "trusted", "/a", "--allow-debugging"}, "Isolated session"},
		{[]string{"--mode", "trusted", "/a", "--no-install-scripts"}, "Isolated session"},
		{[]string{"--mode", "trusted", "--destroy", "octo/repo"}, "--mode applies to"},
		{[]string{"--list", "--mode", "isolated"}, "--mode applies to"},
		{[]string{"explain", "--mode", "trusted"}, "--mode applies to"},
		{[]string{"recover", "show", "abc", "--mode", "trusted"}, "recover list"},
	}
	for _, c := range cases {
		_, err := Parse(c.args)
		if err == nil {
			t.Errorf("%q: accepted, want refusal", c.args)
			continue
		}
		if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want a usage error holding %q", c.args, err, c.want)
		}
	}
}

func TestSignInPolicy(t *testing.T) {
	cfg := config.Default()
	if got := signInPolicy(&Options{}, cfg); got != SignInSession {
		t.Errorf("default %q, want session", got)
	}
	if got := signInPolicy(&Options{SignInEveryTime: true}, cfg); got != SignInEveryOperation {
		t.Errorf("flag %q, want every-operation", got)
	}
	cfg.Trusted.SignIn = SignInEveryOperation
	if got := signInPolicy(&Options{}, cfg); got != SignInEveryOperation {
		t.Errorf("config %q, want every-operation", got)
	}
}

// TestTrustedEveryCommandRuns: every command that takes --mode trusted
// reaches Trusted Mode's own code, never a refusal or an Isolated
// session (D-071). The path does not exist, so each stops at opening it
// (or, run as root, at the refusal of root that comes first).
func TestTrustedEveryCommandRuns(t *testing.T) {
	cfg := t.TempDir() + "/c.json"
	if err := os.WriteFile(cfg, []byte(`{"workspace_root":"`+t.TempDir()+`/w","ui":{"interface":"tui"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := t.TempDir() + "/no-such-repo"
	for _, args := range [][]string{
		{"--config", cfg, "--mode", "trusted", missing},
		{"ui", "--config", cfg, "--mode", "trusted", missing},
		{"git", "--config", cfg, "--mode", "trusted", missing, "status"},
		{"activity", "--config", cfg, "--mode", "trusted", missing},
		{"recover", "list", "--config", cfg, "--mode", "trusted", missing},
	} {
		var out, errb strings.Builder
		code := Main(args, Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb})
		if code == ExitOK || strings.Contains(errb.String(), "has no Trusted Mode") || strings.Contains(errb.String(), "not built") ||
			!(strings.Contains(errb.String(), "no-such-repo") || strings.Contains(errb.String(), "refusing to run as root")) {
			t.Errorf("%q: %d %q", args, code, errb.String())
		}
	}
}

// Managed Mode's operand is OWNER/REPO or the project's folder, however
// Windows writes it (D-086).
func TestParseManaged(t *testing.T) {
	for _, c := range []struct {
		args       []string
		repo, path string
	}{
		{[]string{"octo/WebShop"}, "octo/WebShop", ""},
		{[]string{`C:\src\WebShop`}, "", `C:\src\WebShop`},
		{[]string{`C:/src/WebShop`}, "", `C:/src/WebShop`},
		{[]string{`src\WebShop`}, "", `src\WebShop`},
		{[]string{"."}, "", "."},
		{[]string{"ui", "octo/WebShop", "--web"}, "octo/WebShop", ""},
		{[]string{"git", `.\WebShop`, "status"}, "", `.\WebShop`},
		{[]string{"activity", "octo/WebShop"}, "octo/WebShop", ""},
		{nil, "", ""}, // asks which one
		{[]string{"recover", "list"}, "", ""},
		{[]string{"recover", "list", `C:\src\WebShop`}, "", `C:\src\WebShop`},
	} {
		o, err := Parse(append(c.args, "--mode", "managed"))
		if err != nil {
			t.Errorf("%q: %v", c.args, err)
			continue
		}
		repo := o.Repo + o.Recover.Repo
		if o.ModeName() != ModeManaged || repo != c.repo || o.TrustedPath != c.path {
			t.Errorf("%q: mode %s, repo %q, path %q", c.args, o.ModeName(), repo, o.TrustedPath)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"default"}, "needs a project"}, {[]string{"WebShop"}, "neither OWNER/REPO nor a folder"},
		{[]string{"edit", "o/r"}, "no place in Managed Mode"}, {[]string{"o/r", "--podman"}, "no sandbox"},
		{[]string{"o/r", "--profile", "strict"}, "no sandbox"}, {[]string{"o/r", "--sign-in-every-time"}, "--mode trusted"},
	} {
		if _, err := Parse(append([]string{"--mode", "managed"}, c.args...)); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.args, err, c.want)
		}
	}
	if _, err := Parse([]string{"--mode", "managed", "o/r", "--", "cmd"}); !errors.Is(err, ErrUsage) {
		t.Errorf("a command to run: %v", err)
	}
}

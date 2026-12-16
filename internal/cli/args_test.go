package cli

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		args []string
		want Options
	}{
		{nil, Options{Command: CmdRun}},
		{[]string{"octo/repo"}, Options{Command: CmdRun, Repo: "octo/repo"}},
		{[]string{"--docker"}, Options{Command: CmdRun, Backend: "docker"}},
		{[]string{"--docker", "octo/repo"}, Options{Command: CmdRun, Backend: "docker", Repo: "octo/repo"}},
		{[]string{"octo/repo", "--podman"}, Options{Command: CmdRun, Backend: "podman", Repo: "octo/repo"}},
		{[]string{"--backend", "auto", "octo/repo"}, Options{Command: CmdRun, Backend: "auto", Repo: "octo/repo"}},
		{[]string{"--backend=bubblewrap"}, Options{Command: CmdRun, Backend: "bwrap"}},
		{[]string{"--docker", "--backend", "docker"}, Options{Command: CmdRun, Backend: "docker"}},
		{[]string{"--check"}, Options{Command: CmdCheck}},
		{[]string{"--apparmor-profile"}, Options{Command: CmdAppArmorProfile}},
		{[]string{"--install-scripts", "octo/x"}, Options{Command: CmdRun, Repo: "octo/x", InstallScripts: "on"}},
		{[]string{"--no-install-scripts"}, Options{Command: CmdRun, InstallScripts: "off"}},
		{[]string{"--check", "--verbose", "--profile", "standard"}, Options{Command: CmdCheck, Verbose: true, Profile: "standard"}},
		{[]string{"--version"}, Options{Command: CmdVersion}},
		{[]string{"-h"}, Options{Command: CmdHelp}},
		{[]string{"--destroy", "octo/repo"}, Options{Command: CmdDestroy, Repo: "octo/repo"}},
		{[]string{"--cleanup"}, Options{Command: CmdCleanup}},
		{[]string{"--panic"}, Options{Command: CmdPanic}},
		{[]string{"--config", "/x.json", "--log-file=/tmp/l"}, Options{Command: CmdRun, ConfigPath: "/x.json", LogFile: "/tmp/l"}},
		{[]string{"octo/repo", "--", "make", "--test", "-v"}, Options{Command: CmdRun, Repo: "octo/repo", ExecArgs: []string{"make", "--test", "-v"}}},
		{[]string{"--", "sh", "-c", "echo hi"}, Options{Command: CmdRun, ExecArgs: []string{"sh", "-c", "echo hi"}}},
		{[]string{"--allow-debugging", "octo/repo"}, Options{Command: CmdRun, Repo: "octo/repo", AllowDebugging: true}},
		{[]string{"edit", "octo/repo", "src/main.go"}, Options{Command: CmdRun, Repo: "octo/repo", Edit: true, EditPath: "src/main.go"}},
		{[]string{"edit", "default"}, Options{Command: CmdRun, Edit: true}},
		{[]string{"edit", "--podman", "octo/repo", "a.go", "--profile", "standard"}, Options{Command: CmdRun, Backend: "podman", Repo: "octo/repo", Edit: true, EditPath: "a.go", Profile: "standard"}},
		{[]string{"edit", "octo/repo", "--", "-notes.md"}, Options{Command: CmdRun, Repo: "octo/repo", Edit: true, EditPath: "-notes.md"}},
	}
	for _, c := range cases {
		got, err := Parse(c.args)
		if err != nil {
			t.Errorf("Parse(%q) error: %v", c.args, err)
			continue
		}
		if !reflect.DeepEqual(*got, c.want) {
			t.Errorf("Parse(%q) = %+v, want %+v", c.args, *got, c.want)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	cases := [][]string{
		{"--docker", "--podman"},                      // explicit backends conflict
		{"--podman", "--backend", "bwrap"},            // explicit backend never silently changes
		{"--backend"},                                 // missing value
		{"--backend", "--docker"},                     // value looks like a flag
		{"--backend", "lxc"},                          // unknown backend
		{"--backend="},                                // empty value
		{"--profile", "loose"},                        // unknown profile
		{"--docker=yes"},                              // boolean with value
		{"--frobnicate"},                              // unknown flag
		{"a/b", "c/d"},                                // two repositories
		{"--check", "a/b"},                            // check takes no repo
		{"--version", "--check"},                      // two commands
		{"--destroy"},                                 // destroy needs repo
		{"--destroy", "a/b", "--", "rm"},              // destroy runs nothing
		{"--"},                                        // empty command
		{"--panic", "--", "x"},                        // panic takes no command
		{"--check", "--allow-debugging"},              // debugging is per session
		{"--allow-debugging=yes"},                     // boolean with value
		{"--install-scripts", "--no-install-scripts"}, // conflict
		{"--check", "--no-install-scripts"},           // per session
		{"--install-scripts=yes"},                     // boolean with value
		{"edit"},                                      // edit needs a workspace
		{"edit", "a/b", "x", "y"},                     // one path
		{"edit", "a/b", "../etc/passwd"},              // outside the workspace
		{"edit", "a/b", "/etc/passwd"},                // absolute
		{"edit", "a/b", "--", "make", "x"},            // edit runs no command
		{"edit", "--", "x"},                           // the workspace comes first
		{"edit", "--check", "a/b"},                    // not with another command
	}
	for _, args := range cases {
		_, err := Parse(args)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want error", args)
			continue
		}
		if !errors.Is(err, ErrUsage) {
			t.Errorf("Parse(%q) error %v is not ErrUsage", args, err)
		}
	}
}

func TestCommandString(t *testing.T) {
	for c := CmdRun; c <= CmdPanic; c++ {
		if c.String() == "unknown" {
			t.Errorf("command %d has no name", c)
		}
	}
}

func TestInstallScriptsChoice(t *testing.T) {
	for _, c := range []struct {
		flag, profile string
		want          bool
	}{
		{"", "strict", false}, {"", "standard", true},
		{"on", "strict", true}, {"off", "standard", false},
	} {
		if got := installScripts(c.flag, c.profile); got != c.want {
			t.Errorf("installScripts(%q, %q) = %v, want %v", c.flag, c.profile, got, c.want)
		}
	}
}

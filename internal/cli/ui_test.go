package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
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
	if CmdUI.String() != "ui" {
		t.Errorf("CmdUI is %q", CmdUI)
	}
	for _, bad := range [][]string{
		{"ui"}, {"ui", "a/b", "c/d"}, {"ui", "a/b", "--profile", "loose"}, {"ui", "a/b", "--yes"}, {"ui", "a/b", "--config"},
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
	if code, _, errs := run("web"); code != ExitNotBuiltYet || !strings.Contains(errs, "web interface is not built yet") {
		t.Errorf("web: %d %q", code, errs)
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
			"CHECKPOINT": "HEAD~1", "TEXT": "message", "FILE": "a.txt", "N": "1", "mine|theirs|edited": "mine"}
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

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

func TestParseLevel(t *testing.T) {
	o, err := Parse([]string{"level"})
	if err != nil || o.Command != CmdLevel || o.Level != "" {
		t.Fatalf("%+v %v", o, err)
	}
	o, err = Parse([]string{"level", "expert", "--config=/tmp/c.json"})
	if err != nil || o.Level != "expert" || o.ConfigPath != "/tmp/c.json" {
		t.Fatalf("%+v %v", o, err)
	}
	for _, bad := range [][]string{
		{"level", "guru"}, {"level", "expert", "advanced"}, {"level", "--yes"}, {"level", "--config"},
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// levelCommand runs `gitbox level` on a configuration file of its own.
func levelCommand(t *testing.T) (path string, run func(stdin *os.File, args ...string) (int, string, string), load func() *config.Config) {
	path = filepath.Join(t.TempDir(), "config.json")
	run = func(stdin *os.File, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		env := Env{Stdout: &out, Stderr: &errb}
		if stdin != nil {
			env.Stdin = stdin
		} else {
			env.Stdin = strings.NewReader("")
		}
		code := Main(append([]string{"level", "--config", path}, args...), env)
		return code, out.String(), errb.String()
	}
	load = func() *config.Config {
		t.Helper()
		c, err := config.Load(path, false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	return path, run, load
}

func TestLevelCommand(t *testing.T) {
	path, run, load := levelCommand(t)
	// Not on a terminal it only shows, and writes nothing.
	code, out, _ := run(nil)
	if code != ExitOK || !strings.Contains(out, "beginner (not chosen yet)") || !strings.Contains(out, "gitbox level beginner|advanced|expert") ||
		!strings.Contains(out, "never changes") {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("showing wrote the file: %v", err)
	}

	if code, out, _ = run(nil, "advanced"); code != ExitOK || load().UI.Experience != config.Advanced || !strings.Contains(out, "saved in") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ = run(nil, "advanced"); code != ExitOK || !strings.Contains(out, "already advanced") {
		t.Fatalf("%d %s", code, out)
	}

	// A file Load refuses stops the command before anything is written.
	os.WriteFile(path, []byte(`{"profile":"loose"}`), 0o600)
	if code, _, errs := run(nil, "expert"); code != ExitUsage || !strings.Contains(errs, "profile") {
		t.Fatalf("%d %s", code, errs)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"profile":"loose"}` {
		t.Fatalf("file now %s", b)
	}
}

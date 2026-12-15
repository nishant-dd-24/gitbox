package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/pty"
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

func TestLevelCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	run := func(stdin *os.File, args ...string) (int, string, string) {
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
	load := func() *config.Config {
		t.Helper()
		c, err := config.Load(path, false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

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

	// On a terminal it asks.
	answer := func(a string) (int, string, string) {
		t.Helper()
		m, s, err := pty.Open()
		if err != nil {
			t.Skipf("no pty: %v", err)
		}
		defer m.Close()
		defer s.Close()
		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := m.Read(buf); err != nil {
					return
				}
			}
		}()
		m.Write([]byte(a + "\n"))
		return run(s)
	}
	if code, out, _ = answer("3"); code != ExitOK || load().UI.Experience != config.Expert || !strings.Contains(out, "Choose 1, 2 or 3") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ = answer(""); code != ExitOK || load().UI.Experience != config.Expert || !strings.Contains(out, "Unchanged") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, errs := answer("9"); code != ExitUsage || load().UI.Experience != config.Expert || !strings.Contains(errs, "nothing changed") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, _ = answer("beginner"); code != ExitOK || load().UI.Experience != config.Beginner {
		t.Fatalf("by name: %d", code)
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

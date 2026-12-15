package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

func TestExplainRespectsSetting(t *testing.T) {
	var b bytes.Buffer
	explain(Env{}, &b, "save")
	if b.String() != app.ExplainCheckpoint+"\n" {
		t.Fatalf("on: %q", b.String())
	}
	b.Reset()
	explain(Env{quiet: true}, &b, "save")
	if b.Len() != 0 {
		t.Fatalf("off: %q", b.String())
	}
	explain(Env{quiet: true}, &b, "reset")
	if b.String() != app.ExplainReset+"\n" {
		t.Fatalf("a warning was left out: %q", b.String())
	}
}

func TestExplainCommand(t *testing.T) {
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := Main(append([]string{"explain"}, args...), Env{Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	code, out, _ := run()
	if code != ExitOK || !strings.Contains(out, "force-with-lease") || !strings.Contains(out, "rearrange") {
		t.Fatalf("%d %s", code, out)
	}
	code, out, _ = run("force", "push")
	if code != ExitOK || !strings.Contains(out, "force push: Replacing") || !strings.Contains(out, "Details: git push --force-with-lease") ||
		!strings.Contains(out, "(replace)") {
		t.Fatalf("%d %s", code, out)
	}
	code, out, _ = run("cherry")
	if code != ExitOK || !strings.Contains(out, "(copy)") {
		t.Fatalf("%d %s", code, out)
	}
	for _, l := range strings.Split(out, "\n") {
		if len(l) > 78 {
			t.Errorf("line too long: %q", l)
		}
	}
	if code, _, errs := run("zzz"); code != ExitUsage || !strings.Contains(errs, "nothing to explain") {
		t.Fatalf("%d %s", code, errs)
	}
	if _, err := Parse([]string{"explain", "--x"}); err == nil {
		t.Fatal("option accepted")
	}
}

func TestWrap(t *testing.T) {
	if got := wrap("aa bb cc", "  ", 7); got != "  aa bb\n  cc" {
		t.Fatalf("%q", got)
	}
	if got := wrap("averyveryverylongword x", "", 5); got != "averyveryverylongword\nx" {
		t.Fatalf("%q", got)
	}
}

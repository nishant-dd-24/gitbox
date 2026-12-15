package cli

import (
	"bytes"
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

package version

import (
	"strings"
	"testing"
)

func TestStringContainsVersionAndCommit(t *testing.T) {
	s := String()
	for _, want := range []string{"gitbox", Version, Commit} {
		if !strings.Contains(s, want) {
			t.Fatalf("String() = %q, missing %q", s, want)
		}
	}
}

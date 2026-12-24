package runtimedir

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// checkMemory: Windows has no file system in memory that a program could
// ask for, so nothing secret goes into a session's directory there.
func checkMemory(string) error { return nil }

// Base returns the base directory for session runtime dirs, creating it
// if needed: Gitbox\run in the user's local application data, private to
// the user. The returned candidate explains a failure.
func Base() (string, []Candidate, error) {
	local, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", []Candidate{{"%LocalAppData%", err.Error()}}, fmt.Errorf("no private directory for session state: %w", err)
	}
	p := filepath.Join(local, "Gitbox", "run")
	err = fsafe.MkdirAll(filepath.Dir(p))
	if err == nil {
		err = ensurePrivateDir(p)
	}
	if err != nil {
		return "", []Candidate{{p, err.Error()}}, fmt.Errorf("no private directory for session state: %w", err)
	}
	return p, []Candidate{{p, ""}}, nil
}

//go:build !windows && integration

package test

import (
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// gitboxMakes makes the workspace for repo ("" for the default) under
// root as a session does, recorded as Gitbox's own: a Git operation
// works only on such a workspace. It returns the workspace's path.
func gitboxMakes(t *testing.T, root, repo string) string {
	t.Helper()
	mgr, err := workspace.NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	id, err := workspace.ParseID(repo)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := mgr.Open(id)
	if err != nil {
		t.Fatal(err)
	}
	return ws.Path
}

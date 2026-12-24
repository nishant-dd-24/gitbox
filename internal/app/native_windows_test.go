package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/courier/couriertest"
	"github.com/nishant-dd-24/gitbox/internal/managed"
)

const nativeMode = "in Managed Mode: local steps through gitbox __gitop --managed, those with GitHub through a courier"

// runNative puts l's project into Managed Mode, with the gitbox binary
// bin, and returns the watch that checks every journey's plans.
func runNative(t *testing.T, l *local, bin string) Watch {
	p, err := managed.Create(context.Background(), filepath.Join(t.TempDir(), "state", "managed"), "octo/notes", filepath.Join(t.TempDir(), "notes"), "main")
	if err != nil {
		t.Fatal(err)
	}
	// The journeys compare files byte by byte; line endings have a test
	// of their own in internal/managed.
	if err := os.WriteFile(filepath.Join(p.GitDir(), "info", "attributes"), []byte("* -text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.dir = p.Folder
	gitDirs[l.dir] = p.GitDir()
	git(t, l.dir, "remote", "remove", "origin") // the journeys add their own
	os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("one\n"), 0o644)
	git(t, l.dir, "add", ".")
	git(t, l.dir, "commit", "-q", "-m", "Start notes")
	copies, err := p.OpenCopies(bin, "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	r := &managed.Runner{Project: p, Self: bin, BeforeWrite: copies.BeforeWrite}
	l.native = func(ctx context.Context, c Call) ([]byte, error) {
		if c.Network && r.GitHub == nil {
			exe, err := managed.FindGit()
			if err != nil {
				t.Fatal(err)
			}
			hub := couriertest.New(t, exe)
			hub.Serve("octo/notes", l.remote)
			hub.Private(true)
			r.GitHub = &managed.GitHub{Start: hub.Start, Settings: courier.Settings{Owner: "octo", Repo: "notes", ClientID: "Iv1.test"}}
			t.Cleanup(func() { r.GitHub.Close() })
		}
		return r.Run(ctx, c.Name, c.Request, c.Write, c.Network)
	}
	return p
}

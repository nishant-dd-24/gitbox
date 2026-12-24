//go:build !windows

package trusted

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

func TestSnapshotNative(t *testing.T) {
	ctx := context.Background()
	n, dir := nativeRepo(t)
	state := filepath.Join(t.TempDir(), "state")
	s, err := OpenSnapshotter(n.Repo, state, n.Self, "0123456789abcdef", "boot")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "build"), 0o700)
	os.WriteFile(filepath.Join(dir, "build", "out.bin"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("unsaved work\n"), 0o644)

	m, err := s.Take(ctx, recovery.ReasonSessionStart)
	if err != nil || m == nil {
		t.Fatalf("%v %v", m, err)
	}
	var paths []string
	for _, e := range m.Files {
		paths = append(paths, e.Path)
	}
	sort.Strings(paths)
	if len(paths) != 3 || paths[0] != ".gitignore" || paths[1] != "a.txt" || paths[2] != "draft.txt" {
		t.Fatalf("files %q", paths)
	}
	if m.Consistency != recovery.BestEffort || m.Repo != n.Repo.Path || m.Branch != "main" || m.BaseCommit == "" {
		t.Fatalf("%+v", m)
	}
	if !filepathHasPrefix(s.Store.Dir(), filepath.Join(state, "recovery-trusted")) {
		t.Fatalf("store at %s", s.Store.Dir())
	}
	if again, err := s.Take(ctx, recovery.ReasonSessionEnd); err != nil || again != nil {
		t.Fatalf("an unchanged repository was copied again: %v %v", again, err)
	}

	// Before a write, the work as it stood is kept, then the write runs.
	n.BeforeWrite = s.BeforeWrite
	os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("more unsaved work\n"), 0o644)
	out, err := n.Run(ctx, "discard", request(t, gitop.Request{Op: gitop.OpDiscard, Paths: []string{"a.txt"}}), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res := result(t, out); res.Error != nil {
		t.Fatalf("%s", out)
	}
	infos, err := s.Store.List()
	if err != nil || len(infos) != 2 {
		t.Fatalf("%d snapshots %v", len(infos), err)
	}
	latest, err := s.Store.Latest("0123456789abcdef")
	if err != nil || latest.Reason != recovery.ReasonBeforeGitOp {
		t.Fatalf("%+v %v", latest, err)
	}
	for _, e := range latest.Files {
		if e.Path == "draft.txt" {
			r, _ := s.Store.OpenBlob(e.Blob)
			b, _ := io.ReadAll(r)
			r.Close()
			if string(b) != "more unsaved work\n" {
				t.Fatalf("kept %q", b)
			}
		}
	}
}

func filepathHasPrefix(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && (len(rel) < 3 || rel[:3] != "../")
}

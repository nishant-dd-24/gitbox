package managed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

func (r *rig) session() *Session {
	return &Session{Project: r.p, Copies: r.copies, Runner: r.run, soon: make(chan struct{}, 1), notice: func(string) {}}
}

// all is every file of the project's folder, by its path.
func (r *rig) all() map[string]string {
	r.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(r.p.Folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(r.p.Folder, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		r.Fatal(err)
	}
	return out
}

// changed are the paths of the status, as an undo of everything takes them.
func (r *rig) changed() []string {
	r.Helper()
	st, err := r.do(gitop.Request{Op: gitop.OpStatus})
	if err != nil {
		r.Fatal(err)
	}
	var out []string
	for _, f := range st.Status.Files {
		out = append(out, f.Path)
		if f.Orig != "" {
			out = append(out, f.Orig)
		}
	}
	return out
}

func (r *rig) must(req gitop.Request) *gitop.Result {
	r.Helper()
	out, err := r.do(req)
	if err != nil {
		r.Fatal(err)
	}
	return out
}

// Undo and bring back leave every file byte for byte as it was (T-04).
func TestBringFilesRoundTrips(t *testing.T) {
	bodies := []string{"", "one line", "a\r\nb\r\n", "a\nb\n", "a\r\nb\nc", "\xff\xfea\x00b\x00", "MZ\x00\x01\x02\x00", "caf\u00e9 \u0928\u092e\u0938\u094d\u0924\u0947\r\n", strings.Repeat("x\r\n", 5000)}
	for seed := range int64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rnd := rand.New(rand.NewSource(seed))
			body := func() string { return bodies[rnd.Intn(len(bodies))] + strings.Repeat("y", rnd.Intn(3)) }
			r := newRig(t)
			for i := range 12 {
				r.write(fmt.Sprintf([]string{"Site %d.css", "Pages/Page%d.aspx", "Pages/Admin/\u0928 %d.cs"}[i%3], i), body())
			}
			r.must(gitop.Request{Op: gitop.OpCommit, Message: "Start\n", Paths: r.changed(), Identity: ada})
			s := r.session()
			for range 2 {
				for name := range r.all() {
					switch rnd.Intn(3) {
					case 0:
						r.write(name, body()+"changed")
					case 1:
						os.Remove(filepath.Join(r.p.Folder, filepath.FromSlash(name)))
					}
				}
				r.write(fmt.Sprintf("New/Deep/New%d.aspx", rnd.Intn(100)), body())
				before, paths := r.all(), r.changed()
				r.must(gitop.Request{Op: gitop.OpDiscard, Paths: paths})
				if maps.Equal(before, r.all()) || len(r.changed()) != 0 {
					t.Fatal("nothing was undone")
				}
				files, err := s.BringFiles(t.Context(), r.copies.Before(), nil, nil)
				if err != nil || len(files) == 0 {
					t.Fatalf("%q %v", files, err)
				}
				if now := r.all(); !maps.Equal(before, now) {
					t.Fatalf("%q before and %q now", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(now)))
				}
				if got := r.changed(); !slices.Equal(got, paths) {
					t.Errorf("the status has %q, not %q", got, paths)
				}
			}
		})
	}
}

func TestBringFiles(t *testing.T) {
	r := newRig(t)
	s := r.session()
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		r.write(n, "one\r\n")
	}
	r.must(gitop.Request{Op: gitop.OpCommit, Message: "Start\n", Paths: r.changed(), Identity: ada})
	r.write("a.txt", "mine\r\n")
	r.write("b.txt", "mine\r\n")
	os.Remove(filepath.Join(r.p.Folder, "c.txt"))
	r.write("d.txt", "new\r\n")
	before := r.all()
	r.must(gitop.Request{Op: gitop.OpDiscard, Paths: []string{"a.txt", "b.txt", "c.txt", "d.txt"}})
	id := r.copies.Before()
	i, err := r.copies.Store.Find(id)
	if err != nil || i.Manifest.Action != gitop.OpDiscard || len(i.Manifest.Chosen) != 4 {
		t.Fatalf("the copy does not say what it is: %+v %v", i, err)
	}
	undone := r.all()

	// Another program holds two of them: none is brought back.
	t.Run("in use", func(t *testing.T) {
		openAlone(t, filepath.Join(r.p.Folder, "b.txt"))
		openAlone(t, filepath.Join(r.p.Folder, "c.txt"))
		var ge *gitop.Error
		if _, err := s.BringFiles(t.Context(), id, nil, nil); !errors.As(err, &ge) || ge.Kind != gitop.ErrInUse || !strings.Contains(ge.Detail, "b.txt") || !strings.Contains(ge.Detail, "c.txt") {
			t.Errorf("%v", err)
		}
	})
	if !maps.Equal(undone, r.all()) {
		t.Errorf("files in use: %v", r.all())
	}

	// It fails half way: what was done is taken back.
	for n := range 4 {
		beforeStep = func(done int) error {
			if done == n {
				return errors.New("the disk is full")
			}
			return nil
		}
		_, err = s.BringFiles(t.Context(), id, nil, nil)
		beforeStep = nil
		if err == nil || !maps.Equal(undone, r.all()) {
			t.Errorf("failed after %d: %v, %v", n+1, err, r.all())
		}
	}

	// Changed since: the student says which one stays.
	r.write("a.txt", "newer\r\n")
	os.Remove(filepath.Join(r.p.Folder, "b.txt"))
	r.write("d.txt", "newer\r\n")
	fs, err := s.FromCopy(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, f := range fs {
		said = append(said, fmt.Sprint(f.Path, " ", f.Same, f.Changed, f.There, f.Had))
	}
	if got := strings.Join(said, ", "); got != "a.txt false true true true, b.txt false true false true, c.txt false false true false, d.txt false true true true" {
		t.Errorf("%s", got)
	}
	if _, err := s.BringFiles(t.Context(), id, []string{"b.txt", "a.txt"}, nil); err == nil || r.all()["b.txt"] != "" {
		t.Errorf("no answer for d.txt: %v", err)
	}
	files, err := s.BringFiles(t.Context(), id, []string{"b.txt", "a.txt"}, []string{"d.txt"})
	want := maps.Clone(before)
	want["d.txt"] = "newer\r\n"
	if err != nil || strings.Join(files, " ") != "a.txt b.txt c.txt" || !maps.Equal(want, r.all()) {
		t.Errorf("%q %v %v", files, err, r.all())
	}
	// What was there is in a copy of its own.
	i, err = r.copies.Store.Find(r.copies.Before())
	if err != nil || i.Manifest.Action != "bring-files" || !slices.ContainsFunc(i.Manifest.Files, func(e recovery.Entry) bool { return e.Path == "a.txt" && e.Size == 7 }) {
		t.Errorf("no copy of the newer ones: %+v %v", i, err)
	}
	// Again there is nothing to do but the one left.
	if files, err := s.BringFiles(t.Context(), id, nil, []string{"d.txt"}); err != nil || len(files) != 0 {
		t.Errorf("a second time: %q %v", files, err)
	}

	// A copy that is gone, one without chosen files, and none.
	if err := r.copies.Store.Discard(session, id); err != nil {
		t.Fatal(err)
	}
	r.write("e.txt", "x")
	m, err := r.copies.Take(context.Background(), recovery.ReasonPeriodic)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{id, m.ID, "", "..\\x"} {
		var g *GiveUp
		if _, err := s.BringFiles(t.Context(), id, nil, nil); !errors.As(err, &g) {
			t.Errorf("%q: %v", id, err)
		}
	}
	for n := range r.all() {
		if strings.HasPrefix(n, ".gitbox") {
			t.Errorf("%s is left", n)
		}
	}
}

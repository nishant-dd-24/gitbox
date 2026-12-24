package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeEditor struct {
	state EditorState
	err   error
}

func (e *fakeEditor) Unsaved(context.Context) EditorState { return e.state }
func (e *fakeEditor) Save(context.Context) (EditorState, error) {
	return EditorState{Name: e.state.Name}, e.err
}

func TestEditorWords(t *testing.T) {
	files := func(names ...string) (out []UnsavedFile) {
		for _, n := range names {
			out = append(out, UnsavedFile{Path: n})
		}
		return out
	}
	for _, c := range []struct {
		s    EditorState
		want string
	}{
		{EditorState{Name: "Visual Studio"}, ""},
		{EditorState{Name: "Visual Studio", Unsaved: files("a.cs")}, "Not saved in Visual Studio: a.cs."},
		{EditorState{Name: "Visual Studio", Unsaved: files("1", "2", "3", "4", "5", "6", "7")}, "Not saved in Visual Studio: 1, 2, 3, 4, 5 and 2 more."},
		{EditorState{Name: "Visual Studio", Silent: "it is busy"}, "Gitbox cannot tell whether everything is saved in Visual Studio: it is busy."},
		{EditorState{Name: "Visual Studio", Unsaved: []UnsavedFile{{"a.cs", "it is read-only"}}}, "Not saved in Visual Studio: a.cs. a.cs was not saved: it is read-only."},
	} {
		if got := strings.Join(c.s.Words(), " "); got != c.want || c.s.Clear() != (c.want == "") {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// A checkpoint's review says what the editor has not saved, also when that
// is all there is.
func TestCheckpointAsksTheEditor(t *testing.T) {
	a, l := project(t)
	a.Editor = &fakeEditor{state: EditorState{Name: "Visual Studio", Unsaved: []UnsavedFile{{Path: "typed.cs"}}}}
	_, err := a.PlanCheckpoint(context.Background(), nil)
	var p *Problem
	if !errors.As(err, &p) || !strings.Contains(p.Next, "typed.cs. Save there first.") {
		t.Fatalf("nothing on the disk: %+v", err)
	}
	os.WriteFile(filepath.Join(l.dir, "saved.cs"), []byte("x"), 0o644)
	plan, err := a.PlanCheckpoint(context.Background(), nil)
	if err != nil || len(plan.Files) != 1 || len(plan.Editor.Unsaved) != 1 {
		t.Fatalf("%+v %v", plan, err)
	}
}

func TestSaveInEditor(t *testing.T) {
	ctx := context.Background()
	if s := (&App{}).EditorState(ctx); !s.Clear() {
		t.Errorf("without an editor: %+v", s)
	}
	if _, err := (&App{}).SaveInEditor(ctx); err == nil {
		t.Error("saved without an editor")
	}
	e := &fakeEditor{state: EditorState{Name: "Visual Studio"}, err: errors.New("no room for a copy")}
	var p *Problem
	if _, err := (&App{Editor: e}).SaveInEditor(ctx); !errors.As(err, &p) || p.Kind != ProblemEditor || !strings.Contains(p.Details, "no room") {
		t.Errorf("%+v", err)
	}
}

// While the editor holds unsaved text, or does not say, nothing that
// changes files runs; what changes none does.
func TestNoChangeUnderUnsavedText(t *testing.T) {
	ctx := context.Background()
	unsaved := EditorState{Name: "Visual Studio", Unsaved: []UnsavedFile{{Path: "typed.cs"}}}
	silent := EditorState{Name: "Visual Studio", Silent: "it is busy or shows a dialog"}
	for _, state := range []EditorState{unsaved, silent} {
		a, l := project(t)
		git(t, l.dir, "branch", "topic")
		os.WriteFile(filepath.Join(l.dir, "notes.txt"), []byte("two\n"), 0o644)
		discard, err := a.PlanDiscard(ctx, []string{"notes.txt"})
		if err != nil {
			t.Fatal(err)
		}
		to, err := a.PlanSwitch(ctx, "topic")
		if err != nil {
			t.Fatal(err)
		}
		a.Editor = &fakeEditor{state: state}
		l.writes = nil
		_, derr := a.Discard(ctx, discard)
		_, serr := a.Switch(ctx, to)
		for _, err := range []error{derr, serr} {
			var p *Problem
			if !errors.As(err, &p) || p.Kind != ProblemEditor || !strings.Contains(p.Safe, "Nothing was changed") || p.Next == "" {
				t.Errorf("%+v", err)
			}
		}
		if len(l.writes) != 0 {
			t.Errorf("ran %v", l.writes)
		}
		if _, err := a.NewBranch(ctx, "mine", ""); err != nil {
			t.Errorf("a new branch, which changes no file: %v", err)
		}
		a.Editor = &fakeEditor{state: EditorState{Name: "Visual Studio"}}
		if to, err = a.PlanSwitch(ctx, "topic"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Switch(ctx, to); err != nil {
			t.Errorf("all saved: %v", err)
		}
	}
}

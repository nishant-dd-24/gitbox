package cli

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

type fakeEditor struct {
	state app.EditorState
	saved int
}

func (e *fakeEditor) Unsaved(context.Context) app.EditorState { return e.state }
func (e *fakeEditor) Save(context.Context) (app.EditorState, error) {
	e.saved++
	return app.EditorState{Name: e.state.Name}, nil
}

// Before a checkpoint the command offers to save what the editor has not.
func TestSaveInEditor(t *testing.T) {
	unsaved := app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "a.cs"}}}
	for _, c := range []struct {
		name, answer string
		state        app.EditorState
		saved        int
		says         string
		lacks        bool // the checkpoint will lack something
	}{
		{"yes by default", "\n", unsaved, 1, "Save in Visual Studio first?", false},
		{"no", "n\n", unsaved, 0, "Not saved in Visual Studio: a.cs.", true},
		{"no answer from it", "", app.EditorState{Name: "Visual Studio", Silent: "it is busy"}, 0, "cannot tell", true},
		{"all saved", "", app.EditorState{Name: "Visual Studio"}, 0, "", false},
	} {
		e := &fakeEditor{state: c.state}
		var out bytes.Buffer
		saveInEditor(context.Background(), &app.App{Editor: e}, bufio.NewReader(strings.NewReader(c.answer)), Env{Stdout: &out, Stderr: &out})
		if e.saved != c.saved || !strings.Contains(out.String(), c.says) || strings.Contains(out.String(), app.EditorOnly) != c.lacks || c.says == "" && out.Len() > 0 {
			t.Errorf("%s: saved %d times, said %q", c.name, e.saved, out.String())
		}
	}
}

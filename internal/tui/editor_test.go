package tui

import (
	"context"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
)

// What Visual Studio has not saved is in the review, and v saves it.
func TestUnsavedInTheEditor(t *testing.T) {
	left := app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "Default.aspx.cs"}}}
	plan := cpPlan()
	plan.Editor = left
	e := &app.EditorLink{Name: "Visual Studio", State: func(context.Context) app.EditorState { return left },
		Save: func(context.Context) (app.EditorState, error) {
			s := left
			left = app.EditorState{Name: "Visual Studio"}
			return s, nil
		}}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status(), cpPlan: plan}, Editor: e, Level: config.Beginner, LevelChosen: true, Explain: true}, 100, 40)
	hn.press("c")
	hn.has("Not saved in Visual Studio: Default.aspx.cs.", "A checkpoint holds only what is saved.", "It will save 2 files")
	hn.press("esc", "v")
	hn.has("Save in Visual Studio", "Not saved in Visual Studio: Default.aspx.cs.")
	hn.press("enter", "v")
	hn.has("Everything in this project is saved in Visual Studio.")
	hn.press("enter", "?")
	hn.has("open and unsaved in Visual Studio")
	hn.lacks("inside a sandbox")

	hn = opsHarness(t, &fakeWorkspace{st: status()}, config.Beginner)
	hn.press("v")
	hn.has("Changed files (2)")
}

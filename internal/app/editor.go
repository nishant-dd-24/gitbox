package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// Editor is the program in which the user edits the project's files, as
// far as it tells Gitbox what it has not saved: Visual Studio, in Managed
// Mode (D-086; WINDOWS.md §10, S2 and S7). Git sees only what is saved.
type Editor interface {
	Unsaved(ctx context.Context) EditorState
	// Save has the editor save the project's files, after a recovery copy
	// of what is there now, and says what is still unsaved.
	Save(ctx context.Context) (EditorState, error)
}

// EditorState is what the editor says about the project.
type EditorState struct {
	Name    string // the program's
	Unsaved []UnsavedFile
	// Silent is why the editor gave no usable answer. Unsaved is then not
	// all there may be: no answer never means that nothing is unsaved.
	Silent string
}

// UnsavedFile is a file with changes that the editor has not saved.
type UnsavedFile struct {
	Path string
	Why  string // why it could not be saved; "" when nobody tried
}

// Clear is whether everything is saved, as the editor says itself.
func (s EditorState) Clear() bool { return len(s.Unsaved) == 0 && s.Silent == "" }

// Words say the state in plain language, a sentence each; none when
// everything is saved.
func (s EditorState) Words() []string {
	var w []string
	if n := len(s.Unsaved); n > 0 {
		const most = 5
		names := make([]string, 0, most)
		for _, f := range s.Unsaved[:min(n, most)] {
			names = append(names, f.Path)
		}
		list := strings.Join(names, ", ")
		if n > most {
			list += fmt.Sprintf(" and %d more", n-most)
		}
		w = append(w, fmt.Sprintf("Not saved in %s: %s.", s.Name, list))
		for _, f := range s.Unsaved {
			if f.Why != "" {
				w = append(w, f.Path+" was not saved: "+f.Why+".")
			}
		}
	}
	if s.Silent != "" {
		w = append(w, fmt.Sprintf("Gitbox cannot tell whether everything is saved in %s: %s.", s.Name, s.Silent))
	}
	return w
}

// ProblemEditor: the editor did not save the files.
const ProblemEditor = "editor"

// EditorOnly says what the unsaved text means for a checkpoint.
const EditorOnly = "A checkpoint holds only what is saved."

// changesFiles is whether req makes Git write or delete files of the
// project's.
func changesFiles(req gitop.Request) bool {
	switch req.Op {
	case gitop.OpPull, gitop.OpMerge, gitop.OpResolve, gitop.OpFinish, gitop.OpAbort, gitop.OpDiscard, gitop.OpRevert, gitop.OpCopy, gitop.OpRebase, gitop.OpBringBack, opBringFiles:
		return true
	case gitop.OpSwitch:
		return !req.Create || req.Rev != "" // a new branch starts with the files as they are
	case gitop.OpReset:
		return req.Mode == gitop.ResetHard || req.Mode == gitop.ResetKeep
	}
	return false
}

// editorReady refuses an operation that changes files while the editor
// holds unsaved text (WINDOWS.md §10, S7). Visual Studio, whose file
// changes under such text, either drops the text or, when it is saved,
// writes the old file over the new one: a teammate's work is undone.
func (a *App) editorReady(ctx context.Context, req gitop.Request) error {
	if a.Editor == nil || !changesFiles(req) {
		return nil
	}
	s := a.Editor.Unsaved(ctx)
	if s.Clear() {
		return nil
	}
	p := &Problem{Kind: ProblemEditor, What: strings.Join(s.Words(), " "),
		Safe: "Nothing was changed. Gitbox did not " + describe(req.Op) + ", which would change files while you may be typing in them.",
		Next: "Save there, then try again."}
	if len(s.Unsaved) == 0 {
		p.Next, p.Step = "Answer or close what "+s.Name+" shows, then try again.", StepAgain
	}
	return p
}

// EditorLink is the editor as the interfaces show and use it. Nil when
// Gitbox knows of none.
type EditorLink struct {
	Name  string
	State func(ctx context.Context) EditorState
	Save  func(ctx context.Context) (EditorState, error)
}

// EditorState asks the editor. Without one, everything is saved.
func (a *App) EditorState(ctx context.Context) EditorState {
	if a.Editor == nil {
		return EditorState{}
	}
	return a.Editor.Unsaved(ctx)
}

// SaveInEditor has the editor save the project's files.
func (a *App) SaveInEditor(ctx context.Context) (EditorState, error) {
	if a.Editor == nil {
		return EditorState{}, &Problem{Kind: ProblemInput, What: "Gitbox knows of no editor here that it could ask to save."}
	}
	s, err := a.Editor.Save(ctx)
	if err != nil {
		return s, &Problem{Kind: ProblemEditor, Err: err, Details: err.Error(),
			What: "The files were not saved in " + s.Name + ".",
			Safe: "What you typed is still there, unsaved.",
			Next: "Save them there yourself, then go on."}
	}
	return s, nil
}

// SecondHistory is what another program made in the project's folder, such as
// Visual Studio's "Create Git Repository". It stops saving.
type SecondHistory struct {
	Folder string // it is in this one
	// Steps are its checkpoints, -1 for an unknown number of them, and Newest
	// is when the last one was made.
	Steps  int
	Newest time.Time
}

// RepairLink moves such a history out of the way.
type RepairLink struct {
	Look  func() *SecondHistory // nil when there is none
	Do    func(ctx context.Context) (to string, err error)
	Aside func() []string // where the earlier ones are
}

// OpenLink opens the project's folder and its editor, for the interfaces.
// None of them can name what is opened: they get a list, and choose from it.
type OpenLink struct {
	// Name is the editor's, "" when it is not on this PC.
	Name string
	// Solutions are what the editor can open here, the likeliest first.
	Solutions func() []string
	// Show brings the editor's window to the front that has solution open,
	// or any of Solutions for "", and says whether there is one.
	Show func(solution string) bool
	// Open starts the editor with one of Solutions.
	Open   func(solution string) error
	Folder func() error
}

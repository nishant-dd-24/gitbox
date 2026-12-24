package uiview

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Where the work is and what comes next, worked out in one place so that
// every interface says the same (docs/product-ux/INFORMATION_ARCHITECTURE.md,
// section 3). Nothing here reads or changes anything.

// Work is what is known of a project. What is not known stays zero, and the
// words say that it is not known.
type Work struct {
	Now     time.Time
	Project string // its short name; "" has no project on GitHub
	Status  *gitop.Status
	Last    *gitop.Commit  // the newest checkpoint here
	New     []gitop.Commit // on GitHub and not here, newest first
	Me      string         // the name on this user's checkpoints; "" is not known
	Checked time.Time      // when GitHub was asked last
	// Combining that Gitbox can lead through it.
	Combining bool
	Other     string // who made what is being combined, as People says it
	Combines  bool   // two sides with new work can be combined here
	Paused    bool   // a second history in the folder stops saving
	Second    *app.SecondHistory
	Untouched bool             // nothing was done with the project here yet
	Backup    *app.BackupState // nil where there is none
	Later     bool             // the sign-in was put off
	Editor    *app.EditorState // nil until it was asked
	Opens     string           // what can be opened from here: OpensEditor, OpensFolder or ""
	// Names has other words for buttons, by what they do, for those who
	// chose Git's own.
	Names map[string]string
}

func (w Work) name(do, usual string) string {
	if n := w.Names[do]; n != "" {
		return n
	}
	return usual
}

// The states, in the order in which they win.
const (
	StatePaused    = "paused"
	StateMiddle    = "middle"
	StateChoose    = "choose"
	StateChosen    = "chosen"
	StateEarlier   = "earlier"
	StateConnect   = "connect"
	StateChanged   = "changed"
	StateBoth      = "both"
	StateBehind    = "behind"
	StateAhead     = "ahead"
	StateReady     = "ready"
	StateDone      = "done"
	StateNoHistory = "nothing" // no checkpoint and no file
)

// Action is a button. Do is one of app's Step names, or one of these.
type Action struct {
	Do    string `json:"do"`
	Label string `json:"label"`
}

const (
	DoLater       = "later"
	DoBring       = "bring"
	DoDecline     = "decline"
	DoDiscard     = "discard"
	DoFinish      = "finish"
	DoAbort       = "abort"
	DoConnectSave = "connect-save"
	DoOpen        = "open"   // the project, in its editor
	DoFolder      = "folder" // its folder
	DoRepair      = "repair"
)

// What can be opened: the folder can always be, where the editor can.
const (
	OpensEditor = "editor"
	OpensFolder = "folder"
)

// Signs of a fact.
const (
	SignOK   = "ok"
	SignToDo = "todo"
	SignLook = "look"
)

// Fact is one of the lines that say where the work is.
type Fact struct {
	Key  string  `json:"key"`
	Name string  `json:"name"`
	Sign string  `json:"sign"`
	Text string  `json:"text"`
	Act  *Action `json:"act,omitempty"`
}

// Step is the state of a project in words, with what comes next.
type Step struct {
	State    string   `json:"state"`
	Headline string   `json:"headline"`
	Sentence string   `json:"sentence,omitempty"`
	Note     string   `json:"note,omitempty"` // something else that waits
	Main     *Action  `json:"main,omitempty"`
	Other    []Action `json:"other,omitempty"`
	Facts    []Fact   `json:"facts"`
	Title    string   `json:"title"` // of the window, the state first
	Hint     *Hint    `json:"hint,omitempty"`
}

// Hint is said once to somebody new, when its situation first arises.
type Hint struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Close bool   `json:"close"` // the reader closes it; the others go by themselves
}

// The four hints, in their order. Each goes when its step is done.
const (
	HintStart      = "start"
	HintCheckpoint = "checkpoint"
	HintBackup     = "backup"
	HintGit        = "git"
)

// HintFor is the hint that fits the state, nil for none. There is never more
// than one, and none while something has to be decided.
func HintFor(w Work, s Step, seen func(id string) bool) *Hint {
	b := w.Backup
	switch {
	case s.State == StateChanged && !seen(HintCheckpoint):
		if w.Last == nil { // the sentence says it already
			return nil
		}
		return &Hint{ID: HintCheckpoint, Text: "A checkpoint keeps your project as it is now, so that you can come back to it."}
	case s.State != StateChanged && s.State != StateReady && s.State != StateDone && s.State != StateAhead:
		return nil
	case (s.State == StateReady || s.State == StateDone) && !seen(HintStart):
		return &Hint{ID: HintStart, Text: "Work in Visual Studio as always, and save there with Ctrl+S. Come back here to save a checkpoint."}
	case b != nil && b.Safe() && !b.All && !seen(HintBackup):
		return &Hint{ID: HintBackup, Text: "\u201cBacked up\u201d means that it is safe on GitHub. Your team does not get it until you upload it.", Close: true}
	case w.Editor != nil && w.Editor.Silent == "" && seen(HintCheckpoint) && !seen(HintGit):
		return &Hint{ID: HintGit, Text: "Visual Studio has a Git menu of its own. You do not need it; Gitbox does that part.", Close: true}
	}
	return nil
}

// The words of buttons that a word test may still change (roadmap, Q2).
const (
	wordConnect = "Sign in to GitHub"
	wordAgain   = "Sign in again"
	wordSave    = "Save checkpoint"
	wordGet     = "Get latest"
	wordUpload  = "Upload"
	wordFolder  = "Show the folder"
)

// Next says what is and what comes next. The first state that is true wins;
// the facts tell the rest.
func Next(w Work) Step {
	st := w.Status
	n, conflicts := len(st.Files), 0
	for _, f := range st.Files {
		if f.Kind == gitop.KindConflict {
			conflicts++
		}
	}
	fresh := w.Project != "" && st.Branch != "" && st.Head != "" && !app.OnGitHub(st)
	s := Step{State: StateDone, Title: w.Project}
	title := func(t string) {
		if s.Title = t; w.Project != "" {
			s.Title += ", " + w.Project
		}
	}
	b := w.Backup
	out := b != nil && b.Account == "" && b.CanSign // could sign in and has not
	switch {
	case w.Paused:
		s.State, s.Headline = StatePaused, "Saving is paused"
		s.Sentence = "Another program made a history of its own in this folder. Until that is out of the way, Gitbox cannot save or back up. Your files are not affected."
		s.Note = second(w)
		s.Main, s.Other = &Action{DoRepair, "Repair the folder"}, []Action{{app.StepAgain, "Look again"}}
		title("Saving is paused")
	case w.Combining && conflicts > 0:
		s.State, s.Headline = StateChoose, "Choose what to keep in "+count(conflicts, "file")
		s.Sentence = both(w.Other) + " changed the same lines. Nothing is final until you finish."
		if w.Other == "You" {
			s.Sentence = "You changed the same lines here and on another PC. Nothing is final until you finish."
		}
		s.Main, s.Other = &Action{app.StepSettle, "Choose"}, []Action{{DoAbort, "Go back to before combining"}}
		title(count(conflicts, "choice"))
	case w.Combining:
		s.State, s.Headline = StateChosen, "Everything is chosen"
		s.Sentence = "Look at the result, then finish."
		s.Main, s.Other = &Action{DoFinish, "Finish combining"}, []Action{{DoAbort, "Go back to before combining"}}
		title("Finish combining")
	case middle(st) != "":
		s.State, s.Headline = StateMiddle, "Stopped part-way through "+middle(st)
		s.Sentence = "The terminal interface or 'gitbox git' can finish or stop it."
		title("Stopped part-way")
	case b != nil && len(b.Earlier) > 0 && n == 0:
		e := b.Earlier[0]
		s.State = StateEarlier
		s.Main, s.Other = &Action{DoBring, "Bring it back"}, []Action{{DoDecline, "Delete the backup"}}
		switch {
		case e.Local:
			s.Headline = "You typed something that was never saved"
			s.Other[0].Label = "Keep the saved version"
		case e.Here:
			s.Headline = "You have work from before Gitbox was cut off"
		default:
			s.Headline = "You have newer work from another PC"
		}
		s.Sentence = e.Words(b.Editor)
		title("Work to bring back")
	case out && !w.Later && b.Why == "":
		s.State, s.Headline = StateConnect, wordConnect+" first"
		s.Sentence = "Gitbox then backs up your work by itself, and you can upload it."
		s.Main, s.Other = &Action{app.StepConnect, wordConnect}, []Action{{DoLater, "Not now"}}
		title(wordConnect)
	case out && !w.Later:
		s.State, s.Headline = StateConnect, "You are signed out of GitHub"
		s.Sentence = b.Why
		if !everything(w, fresh) {
			s.Sentence += " " + since(w)
		}
		s.Main, s.Other = &Action{app.StepConnect, wordAgain}, []Action{{DoLater, "Not now"}}
		title("Signed out")
	case n > 0:
		s.State = StateChanged
		s.Headline = "You changed " + count(n, "file") + " since your last checkpoint"
		s.Sentence = last(w)
		if w.Last == nil {
			s.Headline = count(n, "file") + is(n) + "in no checkpoint yet"
			s.Sentence = "A checkpoint keeps your project as it is now, so that you can come back to it."
		}
		s.Main, s.Other = &Action{app.StepSave, w.name(app.StepSave, wordSave)}, []Action{{DoDiscard, w.name(DoDiscard, "Undo changes")}}
		if out && w.Me == "" {
			s.Main = &Action{DoConnectSave, "Sign in and save checkpoint"}
			s.Sentence = "Your first checkpoint needs your name. Gitbox takes it from your GitHub account."
		}
		if b != nil && len(b.Earlier) > 0 {
			s.Note = "There is also work to bring back. Save a checkpoint first; then Gitbox offers it."
		}
		title(count(n, "file") + " to save")
	case st.Ahead > 0 && st.Behind > 0:
		s.State, s.Headline = StateBoth, both(People(w.New, w.Me))+" both have new work"
		if People(w.New, w.Me) == "You" {
			s.Headline = "You have new work here and from another PC"
		}
		title("New work on both sides")
		if !w.Combines {
			s.Sentence = "'gitbox git' in the terminal can combine it. Gitbox does not do that without asking."
			break
		}
		s.Sentence = "Gitbox puts it together. Where both changed the same lines, you choose."
		s.Main = &Action{app.StepCombine, w.name(app.StepCombine, "Combine")}
	case st.Behind > 0:
		who := People(w.New, w.Me)
		s.State, s.Main = StateBehind, &Action{app.StepGet, w.name(app.StepGet, wordGet)}
		s.Headline = who + " uploaded " + count(st.Behind, "checkpoint")
		switch who {
		case "":
			s.Headline = count(st.Behind, "new checkpoint") + is(st.Behind) + "on GitHub"
		case "You":
			s.Headline += " from another PC"
		}
		s.Sentence = subjects(w.New, st.Behind)
		title(count(st.Behind, "checkpoint") + " to get")
	case st.Ahead > 0:
		s.State, s.Headline = StateAhead, count(st.Ahead, "checkpoint")+is(st.Ahead)+"not uploaded yet"
		s.Sentence = "Your team and your teacher cannot see " + them(st.Ahead) + " on GitHub yet."
		if b == nil {
			s.Sentence = "Nobody else can see " + them(st.Ahead) + " on GitHub yet."
		}
		s.Main = &Action{app.StepUpload, w.name(app.StepUpload, wordUpload) + " " + count(st.Ahead, "checkpoint")}
		title(fmt.Sprintf("%d to upload", st.Ahead))
	case fresh:
		s.State, s.Headline = StateAhead, "This is not on GitHub yet"
		s.Sentence = "Nobody else can see " + clip(st.Branch) + " there until you upload it."
		s.Main = &Action{app.StepUpload, w.name(app.StepUpload, wordUpload) + " it"}
		title("Not uploaded")
	case st.Head == "":
		s.State, s.Headline = StateNoHistory, "Nothing has changed yet"
		s.Sentence = "Your changes appear here when you save a file."
	case w.Untouched && b != nil:
		s.State, s.Headline = StateReady, w.Project+" is ready"
		s.Sentence = "Open it in " + b.Editor + " and start working. Gitbox notices when you save."
	default:
		s.Headline = "Everything is saved and uploaded"
		if w.Project == "" {
			s.Headline = "Everything is saved"
		}
		s.Sentence = last(w)
	}
	// Nothing waits here, so what comes next is the work itself.
	if s.State == StateReady || s.State == StateDone || s.State == StateNoHistory {
		folder := Action{DoFolder, wordFolder}
		switch w.Opens {
		case OpensEditor:
			s.Main, s.Other = &Action{DoOpen, "Open in " + editorName(w)}, []Action{folder}
		case OpensFolder:
			s.Main = &folder
			if s.State == StateReady {
				s.Sentence = "Open its files and start working. Gitbox notices when you save."
			}
		}
	}
	s.Facts = facts(w, s, fresh)
	return s
}

// second says what is moved, and what becomes of it.
func second(w Work) string {
	const safe = "Gitbox moves it to a place of its own and deletes nothing."
	h := w.Second
	switch {
	case h == nil || h.Steps < 0:
		return "That history has checkpoints of its own. " + safe
	case h.Steps == 0:
		return "That history is empty. " + safe
	case h.Newest.IsZero():
		return "That history has " + count(h.Steps, "checkpoint") + " of its own. " + safe
	}
	return "That history has " + count(h.Steps, "checkpoint") + " of its own, the newest from " + Clock(w.Now, h.Newest) + ". " + safe
}

func facts(w Work, s Step, fresh bool) []Fact {
	st, n := w.Status, len(w.Status.Files)
	var out []Fact
	add := func(key, name, sign, text, do, label string) {
		f := Fact{Key: key, Name: name, Sign: sign, Text: text}
		if w.Combining && (do == app.StepUpload || do == app.StepGet) {
			do = "" // first one thing, then the other
		}
		// The main button is there already.
		if do != "" && (s.Main == nil || s.Main.Do != do) {
			f.Act = &Action{do, label}
		}
		out = append(out, f)
	}
	e := w.Editor
	switch {
	case w.Paused:
		add("saved", "Saved", SignLook, "Not until the folder is repaired", "", "")
	case w.Combining:
		add("saved", "Saved", SignToDo, "Combining is not finished yet", "", "")
	case e != nil && len(e.Unsaved) > 0:
		them := "Save it there"
		if len(e.Unsaved) > 1 {
			them = "Save them there"
		}
		add("saved", "Saved", SignLook, editorHas(e), app.StepEditor, them)
	case n > 0:
		add("saved", "Saved", SignToDo, count(n, "file")+is(n)+"in no checkpoint yet", "", "")
	case e != nil && e.Silent != "":
		add("saved", "Saved", SignToDo, "Gitbox cannot tell whether everything is saved in "+e.Name+".", "", "")
	case st.Head == "":
		add("saved", "Saved", SignToDo, "There is no checkpoint yet", "", "")
	default:
		add("saved", "Saved", SignOK, "Everything is in a checkpoint", "", "")
	}
	if b := w.Backup; b != nil {
		const name = "Backed up"
		at := Clock(w.Now, b.Time)
		switch {
		case b.Account == "" && everything(w, fresh):
			add("backup", name, SignOK, "GitHub has everything that is in a checkpoint", "", "")
		case b.Account == "" && !b.CanSign:
			add("backup", name, SignLook, "No. Gitbox is not set up here to sign in to GitHub", "", "")
		case b.Account == "":
			add("backup", name, SignLook, since(w), app.StepConnect, wordConnect)
		case b.Trouble != "" && b.Time.IsZero():
			add("backup", name, SignLook, "Not yet: "+sentence(b.Trouble)+" Gitbox keeps trying.", "", "")
		case b.Trouble != "":
			add("backup", name, SignLook, "Not since "+at+": "+sentence(b.Trouble)+" Gitbox keeps trying.", "", "")
		case b.Time.IsZero():
			add("backup", name, SignToDo, "Gitbox is working on it", "", "")
		case len(b.Left) > 0:
			add("backup", name, SignLook, upper(at)+". Only on this PC: "+few(b.Left)+".", "", "")
		default:
			add("backup", name, SignOK, upper(at)+", with everything", "", "")
		}
	}
	if w.Project == "" || w.Paused {
		return out
	}
	const shared = "Uploaded"
	switch {
	case st.Branch == "":
		add("shared", shared, SignToDo, "This is an old checkpoint", "", "")
	case st.Ahead > 0:
		add("shared", shared, SignToDo, count(st.Ahead, "checkpoint")+" to upload", upload(st), w.name(app.StepUpload, wordUpload))
	case fresh:
		add("shared", shared, SignToDo, "Nothing yet", app.StepUpload, w.name(app.StepUpload, wordUpload))
	case st.Head == "":
		add("shared", shared, SignToDo, "Nothing yet", "", "")
	default:
		add("shared", shared, SignOK, "Every checkpoint is on GitHub", "", "")
	}
	const team = "From the team"
	get := app.StepGet
	if st.Ahead > 0 && st.Behind > 0 || st.Branch == "" {
		get = ""
	}
	switch {
	case st.Behind > 0:
		who := People(w.New, w.Me)
		if who != "" && who != "You" {
			who = " from " + who
		} else {
			who = " on GitHub"
		}
		add("team", team, SignLook, count(st.Behind, "checkpoint")+who, get, w.name(app.StepGet, wordGet))
	case w.Checked.IsZero():
		add("team", team, SignToDo, "Not looked at since you opened Gitbox", get, w.name(app.StepGet, wordGet))
	case w.Now.Sub(w.Checked) > stale:
		add("team", team, SignToDo, "Not looked at since "+Clock(w.Now, w.Checked), get, w.name(app.StepGet, wordGet))
	default:
		add("team", team, SignOK, "Nothing new "+Clock(w.Now, w.Checked), get, w.name(app.StepGet, wordGet))
	}
	return out
}

// stale is how long a look at GitHub counts. While somebody is signed in
// there is one every few minutes, so this is for those who are not, and for
// a PC without internet.
const stale = 15 * time.Minute

// upload is the step that a fact offers for checkpoints to upload: none
// while GitHub has newer work, which comes first.
func upload(st *gitop.Status) string {
	if st.Behind > 0 {
		return ""
	}
	return app.StepUpload
}

// everything is whether GitHub has all that is in the folder, uploaded.
func everything(w Work, fresh bool) bool {
	st := w.Status
	return len(st.Files) == 0 && st.Ahead == 0 && !fresh && st.Head != ""
}

// since says from when on the work is only on this PC, for somebody who is
// not signed in.
func since(w Work) string {
	switch b := w.Backup; {
	case !b.Time.IsZero():
		return "What you changed since " + Clock(w.Now, b.Time) + " is only on this PC."
	case !b.Before.IsZero():
		return "What was changed since " + Clock(w.Now, b.Before) + " is only on this PC."
	}
	return "No. Your work is only on this PC."
}

// middle names what was stopped part-way outside of Gitbox's own ways.
func middle(st *gitop.Status) string {
	switch {
	case st.Merging != "":
		return "combining another branch"
	case st.Reverting != "":
		return "undoing a checkpoint"
	case st.Copying != "":
		return "copying a checkpoint"
	case st.Rearranging != "":
		return "rearranging " + clip(st.Rearranging)
	}
	return ""
}

func last(w Work) string {
	c := w.Last
	if c == nil {
		return ""
	}
	who := ""
	if w.Me != "" && c.Author != w.Me && c.Author != "" {
		who = " by " + clip(c.Author)
	}
	return "The last one was \u201c" + short(c.Subject, 80) + "\u201d" + who + ", " + Clock(w.Now, time.Unix(c.When, 0)) + "."
}

// People names who made cs: "You", "Rohan Iyer", "Rohan Iyer and Meera Nair"
// or "3 people". Nobody is "".
func People(cs []gitop.Commit, me string) string {
	var names []string
	seen := map[string]bool{}
	for _, c := range cs {
		if c.Author != "" && !seen[c.Author] {
			seen[c.Author] = true
			names = append(names, clip(c.Author))
		}
	}
	switch {
	case len(names) == 0:
		return ""
	case len(names) == 1 && me != "" && seen[me]:
		return "You"
	case len(names) == 1:
		return names[0]
	case len(names) == 2:
		return names[1] + " and " + names[0]
	}
	return fmt.Sprintf("%d people", len(names))
}

func both(who string) string {
	switch who {
	case "", "You":
		return "You and your team"
	}
	return "You and " + who
}

// subjects are the newest messages, as sentences.
func subjects(cs []gitop.Commit, all int) string {
	const most = 3
	var b strings.Builder
	for _, c := range cs[:min(len(cs), most)] {
		b.WriteString(strings.TrimRight(short(c.Subject, 60), ".") + ". ")
	}
	if n := all - most; n > 0 && len(cs) >= most {
		fmt.Fprintf(&b, "And %d more.", n)
	}
	return strings.TrimSpace(b.String())
}

func editorHas(e *app.EditorState) string {
	name := e.Unsaved[0].Path
	name = clip(name[strings.LastIndexAny(name, `/\`)+1:])
	if n := len(e.Unsaved) - 1; n > 0 {
		return fmt.Sprintf("%s and %d more are not saved in %s", name, n, e.Name)
	}
	return name + " is not saved in " + e.Name
}

// Clock says when t was, for reading: "today at 13:05", "yesterday at
// 16:40", "23 Dec at 16:40", with the year if it was another.
func Clock(now, t time.Time) string {
	if t.IsZero() {
		return "at an unknown time"
	}
	now, t = now.Local(), t.Local()
	at := " at " + t.Format("15:04")
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	switch {
	case day(t) == day(now):
		return "today" + at
	case day(t) == day(now.AddDate(0, 0, -1)):
		return "yesterday" + at
	case t.Year() == now.Year():
		return t.Format("2 Jan") + at
	}
	return t.Format("2 Jan 2006") + at
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func is(n int) string {
	if n == 1 {
		return " is "
	}
	return " are "
}

func them(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// sentence ends s with one full stop.
func sentence(s string) string { return strings.TrimRight(strings.TrimSpace(s), ".") + "." }

func few(l []string) string {
	const most = 2
	if n := len(l) - most; n > 0 {
		return strings.Join(l[:most], "; ") + fmt.Sprintf("; and %d more", n)
	}
	return strings.Join(l, "; ")
}

// clip shortens a name in the middle, and short a message at its end.
func clip(s string) string {
	const most = 32
	s = textsafe.Line(s, 0)
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	r := []rune(s)
	to := len(r) - most/2
	for to < len(r)-1 && unicode.IsMark(r[to]) { // a sign without its letter
		to++
	}
	return string(r[:most/2-1]) + "\u2026" + string(r[to:])
}

func short(s string, most int) string {
	s = strings.TrimSpace(textsafe.Line(s, 0))
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:most-1])) + "\u2026"
}

func editorName(w Work) string {
	if w.Backup != nil && w.Backup.Editor != "" {
		return w.Backup.Editor
	}
	return "Visual Studio"
}

package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/uistate"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// The web interface's API (PLAN 16.3, D-069): JSON over fetch, and
// Server-Sent Events for what arrives on its own. Every Git operation
// goes through internal/app (D-047), each in its own sandbox (D-053);
// the API only shows the review app makes and runs the plan the user
// accepted, one operation at a time. Words are composed here, so the
// page only draws them and the tests read them.

// Workspace is what the web interface asks of internal/app; *app.App has
// it, and tests use a stand-in.
type Workspace interface {
	Status(ctx context.Context) (*gitop.Status, error)
	AllChanges(ctx context.Context, paths []string) (*gitop.Diff, error)
	PlanCheckpoint(ctx context.Context, paths []string) (*app.CheckpointPlan, error)
	Checkpoint(ctx context.Context, p *app.CheckpointPlan, message string) (*gitop.Saved, error)
	PlanUpload(ctx context.Context, fetch bool) (*app.SyncPlan, error)
	Upload(ctx context.Context, p *app.SyncPlan) (*gitop.Moved, error)
	GetLatestNow(ctx context.Context) (*gitop.Moved, *gitop.Log, error)
	Branches(ctx context.Context) (*gitop.Branches, error)
	History(ctx context.Context, rev string, limit int) (*gitop.Log, error)
	PlanDiscard(ctx context.Context, paths []string) (*app.DiscardPlan, error)
	Discard(ctx context.Context, p *app.DiscardPlan) (*gitop.Status, error)
	PlanCombine(ctx context.Context, from string) (*app.CombinePlan, error)
	Combine(ctx context.Context, p *app.CombinePlan) (*gitop.Combined, error)
	ConflictVersions(ctx context.Context, path string) (*gitop.Conflict, error)
	Resolve(ctx context.Context, paths []string, take string) (*gitop.Status, error)
	FinishCombine(ctx context.Context) (*gitop.Saved, error)
	AbortCombine(ctx context.Context) (*gitop.Saved, error)
	Around(ctx context.Context, st *gitop.Status) (last *gitop.Commit, news []gitop.Commit, err error)
	NotUploaded(ctx context.Context) ([]gitop.Commit, error)
	Me() string
	UndoCheckpoint(ctx context.Context, id string) (message string, err error)
}

// Options are what the command line hands the web interface.
type Options struct {
	Repo    string
	Version string
	// Level is the level in force; LevelChosen is false until the user
	// chose one, and the page then asks first (D-060). SaveLevel saves a
	// new choice in the configuration. The level is presentation only
	// (D-024).
	Level       string
	LevelChosen bool
	SaveLevel   func(level string) error
	// Prefs, when set, are the choices of whoever is signed in to GitHub, or
	// of the one who uses this PC. who tells people apart, "" is nobody;
	// known is false for nobody and for somebody new. SavePrefs keeps them
	// (D-087).
	Prefs     func() (who string, p uistate.Prefs, known bool)
	SavePrefs func(uistate.Prefs) error
	// Explain shows what each operation does (ui.explanations); what is
	// lost or set aside is shown either way (D-062).
	Explain bool
	// Sandbox says what each operation runs in.
	Sandbox string
	// Trusted, when set, is a Trusted Mode session: the page says so in
	// its top bar on every view, and Details says what it means.
	Trusted *uiview.Trusted
	// Watch, in Trusted Mode, reads the repository's state and status
	// (app.App.Seen); the page is told when it changes, as other
	// programs change that repository at any moment (D-074, D-082).
	// WatchEvery is how often (0 is WatchEvery's default); a slow read
	// spaces the looks out.
	Watch      func() (string, error)
	WatchEvery time.Duration
	// Editor, when set, is asked what it has not saved, and to save it.
	Editor *app.EditorLink
	// Open, when set, opens the project's folder and its editor. The page
	// only says which of the two it wishes (D-088).
	Open *app.OpenLink
	// Size, when set, is how large a file of the project is, in bytes.
	Size func(path string) int64
	// Repair, when set, is asked with each status: another program may have
	// made a history of its own in the folder, which stops saving.
	Repair *app.RepairLink
	// Idle and SinceInput are for the Server that serves the page: how long
	// it stays open, and for how long nobody has touched this PC (Managed
	// Mode; D-087 c). Zero and nil are the Server's own rule.
	Idle       time.Duration
	SinceInput func() (time.Duration, error)
	// Backup, when set, is the automatic backup to GitHub (Managed Mode).
	Backup *app.BackupLink
	// Browse, when set, opens SignInPage in the user's browser.
	Browse func() error
	// Databases, when set, are the project's (Managed Mode).
	Databases *app.DatabaseLink
	// Removal, when set, takes the project off this PC (Managed Mode).
	Removal *app.RemovalLink
	// EditCommand is the 'gitbox edit' command for this workspace, ready
	// for a terminal, to which the page adds a file's path: the page
	// starts nothing on this computer (D-070). Empty when Blocked.
	EditCommand string
	// Blocked, when set, is why no sandbox can start here: the page shows
	// only that, with how to fix it (the preflight gate, view A).
	Blocked []string
	App     Workspace // nil when Blocked
	// Activity reads the newest entries of what Gitbox changed here.
	Activity func(limit int) ([]activity.Entry, int, error)
	Recovery uiview.Recovery
	Contract *uiview.Contract
	Diagnose func() ([]string, error)
	// Before, when set, says before a session ends what Last would say, and
	// makes a backup first (Managed Mode).
	Before func(ctx context.Context) Ending
	// Last, when set, makes the last copy and backup of a session that
	// ends (Managed Mode), and says what GitHub has then.
	Last func(ctx context.Context) (words []string, safe bool)
	// End stops the web interface (view F); it is called after the
	// answer that says so has been sent.
	End func()
	Now func() time.Time
}

// Ending is what would stay on this PC if the session ended now.
type Ending struct {
	Title string
	Words []string
	Safe  bool // GitHub has the work
	// Connect: a sign-in to GitHub would make it safe. Again: the backup did
	// not work, and another try might.
	Connect, Again bool
}

// quiet is whether there is nothing to ask: GitHub has it all.
func (e *Ending) quiet() bool { return e.Safe && len(e.Words) <= 1 }

// API serves /api/ behind the Server's checks.
type API struct {
	o   Options
	ctx context.Context

	mu        sync.Mutex
	level     string
	chosen    bool
	notes     []string
	teardowns []uiview.Teardown
	broken    int // teardowns that did not destroy their sandbox
	signIn    *SignInCode
	subs      map[chan event]bool
	plans     map[string]*plan
	ending    bool
	draft     string // the message being written, for a page opened again
	prefs     uistate.Prefs
	whose     string   // the account that prefs are of
	seen      seen     // what the state in words was made of last
	offered   []string // the solutions that the page may choose from

	op   sync.Mutex // one operation at a time, as in the TUI
	busy string     // what is running, under mu
	runs sync.WaitGroup
}

// SignInCode is a GitHub device sign-in code a session waits on.
type SignInCode struct {
	URI     string    `json:"uri"`
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
	Why     string    `json:"why,omitempty"` // it is needed once more; one sentence or two
}

type event struct {
	kind string
	data any
}

// plan is a reviewed operation waiting for the user's yes.
type plan struct {
	op   string
	made time.Time
	run  func(ctx context.Context, text string) (*result, error)
}

// planTTL is how long a review stays valid; the workspace may change.
const planTTL = 10 * time.Minute

const maxNotes, maxTeardowns = 200, 50

// NewAPI returns the API; ctx bounds every operation it runs.
func NewAPI(ctx context.Context, o Options) *API {
	if o.Now == nil {
		o.Now = time.Now
	}
	a := &API{o: o, ctx: ctx, level: o.Level, chosen: o.LevelChosen,
		subs: map[chan event]bool{}, plans: map[string]*plan{}}
	if !config.ValidLevel(a.level) {
		a.level = config.Beginner
	}
	a.o.Level = a.level
	a.whoIsHere()
	if o.Watch != nil {
		every := o.WatchEvery
		if every <= 0 {
			every = WatchEvery
		}
		a.runs.Add(1)
		go a.watch(every)
	}
	return a
}

// WatchEvery is how often a Trusted Mode repository's state is read.
const WatchEvery = 2 * time.Second

// watch tells the page when the repository changed, so it reads the
// status again; the page's reviews are checked again when carried out.
func (a *API) watch(every time.Duration) {
	defer a.runs.Done()
	look := func() (string, time.Duration) {
		start := time.Now()
		s, err := a.o.Watch()
		if err != nil {
			s = "" // unreadable: shown when the status is read
		}
		return s, time.Since(start)
	}
	last, took := look()
	// The page may have read the status before this first look and missed
	// a change made in between: it reads it again once.
	a.publish("changed", true)
	for {
		// A large repository's status is slow: its looks are spaced so
		// that they take a tenth of the time at most.
		t := time.NewTimer(max(every, 10*took))
		select {
		case <-a.ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		var now string
		now, took = look()
		if now != last {
			last = now
			a.publish("changed", true)
		}
	}
}

// Wait waits for running operations; each is a sandbox that cleans up
// when the API's context ends.
func (a *API) Wait() { a.runs.Wait() }

func (a *API) publish(kind string, data any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.publishLocked(kind, data)
}

func (a *API) publishLocked(kind string, data any) {
	for ch := range a.subs {
		select {
		case ch <- event{kind, data}:
		default: // a reader that fell behind reloads the state
		}
	}
}

// Note shows a line a session wrote to standard error.
func (a *API) Note(line string) {
	line = textsafe.Line(line, 300)
	if line == "" {
		return
	}
	a.mu.Lock()
	a.notes = append(a.notes, line)
	if len(a.notes) > maxNotes {
		a.notes = a.notes[len(a.notes)-maxNotes:]
	}
	a.publishLocked("note", line)
	a.mu.Unlock()
}

// ShowSignIn shows a sign-in code while a session waits for it; nil
// takes it away.
func (a *API) ShowSignIn(c *SignInCode) {
	if c != nil {
		c = &SignInCode{URI: textsafe.Line(c.URI, 200), Code: textsafe.Line(c.Code, 40), Expires: c.Expires}
	}
	a.mu.Lock()
	a.signIn = c
	a.publishLocked("signin", c)
	a.mu.Unlock()
}

// ShowBackup tells the page where the backup to GitHub stands now.
func (a *API) ShowBackup() {
	if b := a.backupOut(); b != nil {
		a.whoIsHere()
		a.publish("backup", b)
		a.restate()
		if n := a.o.Backup.State().News; a.found(n) {
			a.publish("changed", true)
		}
	}
}

type backupJSON struct {
	Words   []string      `json:"words"`
	Safe    bool          `json:"safe"`
	SignIn  bool          `json:"signIn"` // the user can sign in, and is not
	SignOut bool          `json:"signOut"`
	Account string        `json:"account"` // who is signed in; "" is nobody
	Explain string        `json:"explain"`
	Earlier []earlierJSON `json:"earlier"`
	Stopped string        `json:"stopped"` // shown once Gitbox no longer answers
}

type earlierJSON struct {
	ID    string `json:"id"`
	Words string `json:"words"`
	Local bool   `json:"local"` // typing that was never saved, on this PC
}

func (a *API) backupOut() *backupJSON {
	if a.o.Backup == nil {
		return nil
	}
	s := a.o.Backup.State()
	out := &backupJSON{Words: []string{}, Safe: s.Safe(), SignIn: s.CanSign && s.Account == "", SignOut: s.Account != "", Account: textsafe.Line(s.Account, 100),
		Explain: textsafe.Line(a.words(app.ExplainBackup(s.Repo, s.Editor)), 1000), Earlier: []earlierJSON{}, Stopped: s.AfterStop()}
	for _, w := range s.Words() {
		out.Words = append(out.Words, textsafe.Line(a.words(w), 1000))
	}
	for _, e := range s.Earlier {
		out.Earlier = append(out.Earlier, earlierJSON{textsafe.Line(e.ID, 80), textsafe.Line(e.Words(s.Editor), 1000), e.Local})
	}
	return out
}

func (a *API) noBackup(w http.ResponseWriter) bool {
	if a.o.Backup == nil {
		refuse(w, http.StatusNotFound, "Gitbox does not back this project up to GitHub.", "")
		return true
	}
	return false
}

// backupSignIn starts a sign-in and answers at once: the code comes with
// the events, and the other operations go on meanwhile.
func (a *API) backupSignIn(w http.ResponseWriter, _ *http.Request) {
	if a.noBackup(w) {
		return
	}
	a.mu.Lock()
	if a.ending {
		a.mu.Unlock()
		refuse(w, http.StatusConflict, "The interface is stopping.", "")
		return
	}
	a.runs.Add(1)
	a.seen.later = false
	a.mu.Unlock()
	go func() {
		defer a.runs.Done()
		if err := a.o.Backup.SignIn(a.ctx); err != nil && a.ctx.Err() == nil {
			p := &app.Problem{What: err.Error()}
			errors.As(err, &p)
			a.publish("signinfailed", problemJSON{What: textsafe.Line(a.words(p.What), 400), Safe: textsafe.Line(a.words(p.Safe), 400), Next: textsafe.Line(a.words(p.Next), 400)})
			a.Note(strings.TrimSpace(p.What + " " + p.Next))
			return
		}
		a.ShowBackup() // what waits for the sign-in hears of it here
	}()
	writeJSON(w, http.StatusOK, map[string]any{})
}

// signInLater ends a sign-in that waits for the user.
func (a *API) signInLater(w http.ResponseWriter, _ *http.Request) {
	if a.noBackup(w) {
		return
	}
	a.o.Backup.Later()
	a.mu.Lock()
	a.seen.later = true
	a.mu.Unlock()
	a.restate()
	writeJSON(w, http.StatusOK, map[string]any{})
}

// backupSignOut answers once the user is signed out, after a last backup.
// The other operations go on meanwhile, but for those that need GitHub.
func (a *API) backupSignOut(w http.ResponseWriter, _ *http.Request) {
	if a.noBackup(w) {
		return
	}
	a.mu.Lock()
	if a.ending {
		a.mu.Unlock()
		refuse(w, http.StatusConflict, "The interface is stopping.", "")
		return
	}
	a.runs.Add(1)
	a.mu.Unlock()
	defer a.runs.Done()
	if err := a.o.Backup.SignOut(a.ctx); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backup": a.backupOut()})
}

func (a *API) backupBring(w http.ResponseWriter, r *http.Request) {
	a.earlier(w, r, "bringing back a backup", func(ctx context.Context, id string) (string, error) {
		m, err := a.o.Backup.BringBack(ctx, id)
		if err != nil {
			return "", err
		}
		return app.Brought(m), nil
	})
}

func (a *API) backupDelete(w http.ResponseWriter, r *http.Request) {
	a.earlier(w, r, "deleting a backup", func(ctx context.Context, id string) (string, error) {
		_, done := app.EarlierBackup{}.Drop()
		if e := a.o.Backup.State().With(id); e != nil {
			_, done = e.Drop()
		}
		return done, a.o.Backup.Delete(ctx, id)
	})
}

// earlier does something with one earlier backup.
func (a *API) earlier(w http.ResponseWriter, r *http.Request, what string, do func(ctx context.Context, id string) (string, error)) {
	var in struct {
		ID string `json:"id"`
	}
	if a.noBackup(w) || !decode(w, r, &in) || !a.begin(w, what) {
		return
	}
	defer a.finish()
	said, err := do(a.opContext(), in.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"said": strings.TrimSuffix(textsafe.Line(a.words(said), 400), "."), "lines": []Line{}, "backup": a.backupOut()})
}

// Teardown records how a sandbox was taken apart.
func (a *API) Teardown(t uiview.Teardown) {
	t = t.Clean()
	a.mu.Lock()
	a.teardowns = append(a.teardowns, t)
	if len(a.teardowns) > maxTeardowns {
		a.teardowns = a.teardowns[len(a.teardowns)-maxTeardowns:]
	}
	if !t.Destroyed {
		a.broken++
	}
	a.publishLocked("teardown", teardownJSON(t))
	a.mu.Unlock()
}

// Line is one line of a review or a result, drawn by the page.
type Line struct {
	// Kind: strong, plain, second, ok, warn, danger, item (State says
	// what happened to the file), commit (ID is a short id).
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	State string `json:"state,omitempty"`
	ID    string `json:"id,omitempty"`
}

func say(kind, text string) Line { return Line{Kind: kind, Text: text} }

// problemJSON is an app.Problem, or another error, in words.
type problemJSON struct {
	What    string `json:"what"`
	Safe    string `json:"safe,omitempty"`
	Next    string `json:"next,omitempty"`
	Details string `json:"details,omitempty"`
	// Ask is a message to send to whoever can solve it.
	Ask string `json:"ask,omitempty"`
	// Kind is one of app's Problem values: the page offers the next step
	// for some.
	Kind string `json:"kind,omitempty"`
	// Do is the step that leads on, one of app's: the page has a button for
	// each. Stands: the review holds, and can be carried out after it.
	Do     string `json:"do,omitempty"`
	Stands bool   `json:"stands,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// fail answers with err in plain words. A Problem is the user's to act
// on (409); anything else is Gitbox's (500), and its text is cleaned.
func (a *API) fail(w http.ResponseWriter, err error) { a.failed(w, err, false) }

func (a *API) failed(w http.ResponseWriter, err error, stands bool) {
	var p *app.Problem
	if errors.As(err, &p) {
		writeJSON(w, http.StatusConflict, map[string]any{"problem": problemJSON{
			What: textsafe.Line(a.words(p.What), 400), Safe: textsafe.Line(a.words(p.Safe), 400),
			Next: textsafe.Line(a.words(p.Next), 400), Details: textsafe.Text(p.Details, 2000, ""), Kind: p.Kind, Ask: textsafe.Text(p.Ask, 1000, ""),
			Do: p.Lead(a.o.Backup != nil && a.o.Backup.State().CanSign), Stands: stands,
		}})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"problem": problemJSON{
		What:    "Gitbox could not do that.",
		Details: textsafe.Text(err.Error(), 2000, ""), Do: app.StepAgain, Stands: stands,
	}})
}

func refuse(w http.ResponseWriter, code int, what, next string) {
	writeJSON(w, code, map[string]any{"problem": problemJSON{What: what, Next: next}})
}

// ServeHTTP routes /api/. Reads are GET; anything that changes state or
// starts a sandbox is POST, which the Server lets through only with the
// page's own Origin and CSRF header.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	type route struct {
		method string
		h      func(http.ResponseWriter, *http.Request)
		app    bool // needs a workspace: refused behind the preflight gate
	}
	routes := map[string]route{
		"state":            {"GET", a.state, false},
		"events":           {"GET", a.events, false},
		"level":            {"POST", a.setLevel, false},
		"theme":            {"POST", a.setTheme, false},
		"hint":             {"POST", a.closeHint, false},
		"draft":            {"POST", a.setDraft, false},
		"status":           {"GET", a.status, true},
		"diff":             {"GET", a.diff, true},
		"changes":          {"GET", a.changes, true},
		"editor":           {"GET", a.editor, true},
		"editor/save":      {"POST", a.editorSave, true},
		"open":             {"POST", a.open, true},
		"backup/signin":    {"POST", a.backupSignIn, true},
		"backup/later":     {"POST", a.signInLater, true},
		"backup/browse":    {"POST", a.browse, true},
		"backup/signout":   {"POST", a.backupSignOut, true},
		"backup/bring":     {"POST", a.backupBring, true},
		"backup/delete":    {"POST", a.backupDelete, true},
		"history":          {"GET", a.history, true},
		"branches":         {"GET", a.branches, true},
		"activity":         {"GET", a.activity, false},
		"plan":             {"POST", a.plan, true},
		"run":              {"POST", a.run, true},
		"undo":             {"POST", a.undo, true},
		"conflict":         {"GET", a.conflict, true},
		"settle":           {"POST", a.settle, true},
		"finish":           {"POST", a.finishCombine, true},
		"recovery":         {"GET", a.recovery, false},
		"recovery/details": {"GET", a.recoveryDetails, false},
		"recovery/restore": {"POST", a.recoveryRestore, false},
		"recovery/discard": {"POST", a.recoveryDiscard, false},
		"diagnose":         {"POST", a.diagnose, false},
		"end":              {"POST", a.end, false},
		"repair":           {"POST", a.repair, true},
		"remove":           {"POST", a.remove, true},
		"databases":        {"GET", a.databases, true},
		"database":         {"POST", a.database, true},
	}
	rt, ok := routes[path]
	if !ok {
		refuse(w, http.StatusNotFound, "Gitbox has nothing at that address.", "")
		return
	}
	if r.Method != rt.method && !(rt.method == "GET" && r.Method == http.MethodHead) {
		w.Header().Set("Allow", rt.method)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if rt.app && a.o.App == nil {
		refuse(w, http.StatusConflict, "No sandbox can start on this computer as it is set up now.", "The preflight check says why and how to fix it.")
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	}
	rt.h(w, r)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		refuse(w, http.StatusUnsupportedMediaType, "The page sent something Gitbox does not read.", "")
		return false
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		refuse(w, http.StatusBadRequest, "The page sent something Gitbox does not read.", "")
		return false
	}
	return true
}

// opLabel is how a button names an operation at each level (spec §4):
// a beginner's words, Git's word, and for experts the Git command.
type opLabel struct {
	Label   string `json:"label"`
	Command string `json:"command,omitempty"`
	Explain string `json:"explain,omitempty"`
	Warns   bool   `json:"warns,omitempty"`
}

var gitLabels = map[string]string{
	"save": "Commit", "upload": "Push", "get": "Pull", "discard": "Discard changes", "branches": "Branches", "combine": "Merge", "finish": "Finish merging",
}

var plainLabels = map[string]string{
	"save": "Save checkpoint", "upload": "Upload", "get": "Get latest", "discard": "Undo changes", "branches": "Work areas", "combine": "Combine with GitHub", "finish": "Finish combining",
}

func (a *API) labels(level string, explain bool) map[string]opLabel {
	out := map[string]opLabel{}
	for id, plain := range plainLabels {
		o, _ := app.Lookup(id)
		l := opLabel{Label: plain, Explain: a.o.Backup.Explain(id, explain), Warns: o.Warns}
		if level != config.Beginner {
			l.Label = gitLabels[id]
		}
		if o.CommandShownAt(level) {
			l.Command = o.Command
		}
		if id == "combine" && l.Explain != "" { // here it is always GitHub's work
			l.Explain = "Combining puts GitHub's new checkpoints and yours together on this computer. Where both changed the same lines, you choose which to keep."
		}
		if a.managed() && level == config.Beginner {
			l.Explain = app.Student(l.Explain)
		}
		out[id] = l
	}
	return out
}

type contractJSON struct {
	Backend string    `json:"backend"`
	Profile string    `json:"profile"`
	Checked time.Time `json:"checked"`
	Rows    []struct {
		What     string `json:"what"`
		Enforced bool   `json:"enforced"`
	} `json:"rows"`
	Limits []string `json:"limits"`
}

func contractOut(c *uiview.Contract) *contractJSON {
	if c == nil {
		return nil
	}
	out := &contractJSON{Backend: textsafe.Line(c.Backend, 40), Profile: textsafe.Line(c.Profile, 40), Checked: c.Checked, Limits: []string{}}
	for _, r := range c.Rows {
		out.Rows = append(out.Rows, struct {
			What     string `json:"what"`
			Enforced bool   `json:"enforced"`
		}{textsafe.Line(r.What, 200), r.Enforced})
	}
	for _, l := range c.Limits {
		out.Limits = append(out.Limits, textsafe.Line(l, 200))
	}
	return out
}

type teardownOut struct {
	What      string    `json:"what"`
	Ended     time.Time `json:"ended"`
	Destroyed bool      `json:"destroyed"`
	Steps     []struct {
		Name  string `json:"name"`
		State string `json:"state"`
		Err   string `json:"err,omitempty"`
		Tries int    `json:"tries,omitempty"`
	} `json:"steps"`
}

func teardownJSON(t uiview.Teardown) teardownOut {
	out := teardownOut{What: t.What, Ended: t.Ended, Destroyed: t.Destroyed}
	for _, s := range t.Steps {
		out.Steps = append(out.Steps, struct {
			Name  string `json:"name"`
			State string `json:"state"`
			Err   string `json:"err,omitempty"`
			Tries int    `json:"tries,omitempty"`
		}{s.Name, s.State, s.Err, s.Tries})
	}
	return out
}

type levelJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

func (a *API) state(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	level, chosen := a.level, a.chosen
	notes := append([]string{}, a.notes...)
	tds := make([]teardownOut, 0, len(a.teardowns))
	for _, t := range a.teardowns {
		tds = append(tds, teardownJSON(t))
	}
	broken, signIn, busy, ending, draft, theme := a.broken, a.signIn, a.busy, a.ending, a.draft, a.prefs.Theme
	a.mu.Unlock()
	blocked := []string{}
	for _, b := range a.o.Blocked {
		blocked = append(blocked, textsafe.Line(b, 400))
	}
	var levels []levelJSON
	for _, l := range config.Levels {
		sum := app.LevelSummary[l]
		if a.managed() {
			sum = strings.TrimSuffix(sum, " and the sandbox's settings")
		}
		levels = append(levels, levelJSON{l, strings.ToUpper(l[:1]) + l[1:], sum})
	}
	name := a.o.Repo
	if name == "" {
		name = "default"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo":        textsafe.Line(name, 200),
		"version":     textsafe.Line(a.o.Version, 80),
		"level":       level,
		"plain":       a.plain(),
		"levelChosen": chosen || a.managed(), // a student is asked nothing before the work (UX-18)
		"levels":      levels,
		"explain":     a.o.Explain,
		"sandbox":     textsafe.Line(a.o.Sandbox, 200),
		"trusted":     trustedOut(a.o.Trusted),
		"blocked":     blocked,
		"contract":    contractOut(a.o.Contract),
		"teardowns":   tds,
		"broken":      broken,
		"notes":       notes,
		"signIn":      signIn,
		"busy":        busy,
		"ending":      ending,
		"draft":       draft,
		"theme":       theme,
		"labels":      a.labels(level, a.o.Explain),
		"canDiagnose": a.o.Diagnose != nil,
		"edit":        editCommand(a.o.EditCommand),
		"editor":      a.editorName(),
		"opens":       a.opens(),
		"aside":       a.aside(),
		"browse":      a.o.Browse != nil,
		"backup":      a.backupOut(),
		"removable":   a.o.Removal != nil,
		"databases":   a.o.Databases != nil,
		"combines":    a.managed(),
		"stopped":     a.stopped(),
	})
}

// stopped is what the page says when Gitbox does not answer any more. It
// has to know it beforehand.
func (a *API) stopped() problemJSON {
	if a.managed() {
		return problemJSON{What: "Gitbox is closed", Safe: "Your files are on this PC.", Next: "To go on, open Gitbox from the Start menu. It opens a new page."}
	}
	return problemJSON{What: "Gitbox is closed", Safe: "Your files are on this computer.", Next: "To go on, start Gitbox again in the terminal. It opens a new page."}
}

func (a *API) editorName() string {
	if a.o.Editor == nil {
		return ""
	}
	return a.o.Editor.Name
}

func editorWords(s app.EditorState) []string {
	out := []string{}
	for _, w := range s.Words() {
		out = append(out, textsafe.Line(w, 1000))
	}
	return out
}

// editor is what the user's editor holds unsaved: it asks when the page
// asks, as typing changes nothing that Gitbox could watch.
func (a *API) editor(w http.ResponseWriter, r *http.Request) {
	if a.o.Editor == nil {
		refuse(w, http.StatusNotFound, "Gitbox knows of no editor here.", "")
		return
	}
	s := a.o.Editor.State(r.Context())
	writeJSON(w, http.StatusOK, a.editorOut(s))
}

func (a *API) editorSave(w http.ResponseWriter, _ *http.Request) {
	if a.o.Editor == nil {
		refuse(w, http.StatusNotFound, "Gitbox knows of no editor here.", "")
		return
	}
	if !a.begin(w, "saving in "+a.o.Editor.Name) {
		return
	}
	defer a.finish()
	s, err := a.o.Editor.Save(a.opContext())
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.editorOut(s))
}

// setDraft keeps the message that is being written, until a checkpoint has it
// or Gitbox ends: a page that took a break opens in another tab, which has
// nothing of the first. It is in memory only, as the next student may use
// the same browser.
func (a *API) setDraft(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	a.draft = textsafe.Text(in.Text, 8000, "")
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (a *API) setLevel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Level string `json:"level"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !config.ValidLevel(in.Level) {
		refuse(w, http.StatusBadRequest, "That is not an experience level.", "Choose beginner, advanced or expert.")
		return
	}
	var saveErr error
	if a.o.SaveLevel != nil {
		saveErr = a.o.SaveLevel(in.Level)
	} else {
		saveErr = a.choose(func(p *uistate.Prefs) { p.Level = in.Level })
	}
	a.mu.Lock()
	a.level, a.chosen = in.Level, true
	a.publishLocked("level", in.Level)
	a.mu.Unlock()
	out := map[string]any{"level": in.Level}
	if saveErr != nil {
		// The choice holds for this interface; it is only not kept.
		out["note"] = "The level is in use here, but could not be saved for next time: " + textsafe.Line(saveErr.Error(), 300)
	}
	writeJSON(w, http.StatusOK, out)
}

// The events stream (Server-Sent Events): sign-in codes, teardowns,
// notes, the level, what is running, and the end.
func (a *API) events(w http.ResponseWriter, r *http.Request) {
	ch := make(chan event, 64)
	a.mu.Lock()
	a.subs[ch] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.subs, ch)
		a.mu.Unlock()
	}()
	stream(w, r, ch, a.ctx.Done())
}

// stream writes the events that come on ch until the reader leaves, over is
// closed, or one of them is the last.
func stream(w http.ResponseWriter, r *http.Request, ch <-chan event, over <-chan struct{}) {
	fl, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": gitbox\n\n")
	fl.Flush()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-over:
			return
		case <-tick.C:
			fmt.Fprint(w, ": still here\n\n")
		case e := <-ch:
			b, err := json.Marshal(e.data)
			if err != nil {
				continue
			}
			// JSON has no raw newlines, so one data line carries it.
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.kind, b)
			if e.kind == "ending" || e.kind == "opened" {
				// Nothing follows it; closing the stream lets the server
				// stop without cutting the page off.
				fl.Flush()
				return
			}
		}
		fl.Flush()
	}
}

// fileJSON is a changed file, in words.
type fileJSON struct {
	Path  string `json:"path"`
	Orig  string `json:"orig,omitempty"`
	Code  string `json:"code"` // M, A, D, R, ?, U: one character for the list
	State string `json:"state"`
	// Edit is the command that opens the file in an editor, to copy
	// into a terminal (D-070); none for a deleted file, or for a path
	// the page could not show exactly.
	Edit string `json:"edit,omitempty"`
}

func fileCode(f gitop.File) string {
	switch f.Kind {
	case gitop.KindUntracked:
		return "?"
	case gitop.KindConflict:
		return "U"
	case gitop.KindRenamed:
		return "R"
	}
	c := f.Worktree
	if c == "." || c == "" {
		c = f.Index
	}
	if len(c) != 1 {
		return "M"
	}
	return c
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	// Git may well read the state beside another history, and yet save
	// nothing.
	s, stopped := &gitop.Status{}, a.paused() != nil
	if !stopped {
		var err error
		if s, err = a.o.App.Status(r.Context()); err != nil {
			a.fail(w, err)
			return
		}
	}
	files := make([]fileJSON, 0, len(s.Files))
	for _, f := range s.Files {
		fj := fileJSON{Path: textsafe.Line(f.Path, 0), Orig: textsafe.Line(f.Orig, 0), Code: fileCode(f), State: app.FileState(f)}
		if a.plain() {
			fj.State = plainState(fj.State)
		}
		if c := editCommand(a.o.EditCommand); c != "" && fj.Code != "D" && fj.Path == f.Path {
			fj.Edit = c + " -- " + textsafe.ShellQuote(f.Path)
		}
		files = append(files, fj)
	}
	middle := ""
	for _, x := range []struct{ v, w string }{
		{s.Merging, "combining another branch"}, {s.Reverting, "undoing a checkpoint"},
		{s.Copying, "copying a checkpoint"}, {s.Rearranging, "rearranging " + s.Rearranging},
	} {
		if x.v != "" && (x.v != s.Merging || !a.managed()) {
			middle = "Stopped part-way through " + x.w + "; the terminal interface or 'gitbox git' can finish or stop it."
			break
		}
	}
	combining := a.combining(r.Context(), s)
	writeJSON(w, http.StatusOK, map[string]any{
		"next":   a.next(r.Context(), s, combining, stopped),
		"branch": textsafe.Line(s.Branch, 200), "head": s.Head, "upstream": textsafe.Line(s.Upstream, 200),
		"ahead": s.Ahead, "behind": s.Behind, "sync": a.words(app.Sync(s)), "fresh": fresh(s),
		"files": files, "rows": rowsOf(s.Files), "middle": middle, "combining": combining,
	})
}

// fresh is whether the branch is still to be uploaded for the first time,
// or again: there is no copy on GitHub to count checkpoints against.
func fresh(s *gitop.Status) bool { return s.Branch != "" && s.Head != "" && !app.OnGitHub(s) }

// diffLine is one line of a patch, classified for the page.
type diffLine struct {
	Kind string `json:"kind"` // file, hunk, add, del, ctx, meta
	Text string `json:"text"`
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
}

var hunkHead = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// hunkRange reads where a hunk starts and how many lines it has: one when
// it does not say.
func hunkRange(start, count string) (int, int) {
	s, _ := strconv.Atoi(start)
	if count == "" {
		return s, 1
	}
	n, _ := strconv.Atoi(count)
	return s, n
}

// onlyCRLF says whether every line of a patch's files ends as Windows ends
// lines: then the page need not show it on each of them.
func onlyCRLF(lines []string) bool {
	any := false
	for _, l := range lines {
		if l == "" || !strings.Contains("+- ", l[:1]) || strings.HasPrefix(l, "+++ ") || strings.HasPrefix(l, "--- ") {
			continue
		}
		if !strings.HasSuffix(l, "\r") {
			return false
		}
		any = true
	}
	return any
}

// maxDiffLines bounds what one answer carries; the rest is counted.
const maxDiffLines = 5000

func splitPatch(patch string) (out []diffLine, more int) {
	var oldN, newN, oldLeft, newLeft int
	all := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	crlf := onlyCRLF(all)
	for _, l := range all {
		if len(out) >= maxDiffLines {
			more++
			continue
		}
		// Inside a hunk a line that was "-- x" reads "--- x", and is no
		// file's name.
		inside := (oldLeft > 0 || newLeft > 0) && l != "" && strings.Contains("+- ", l[:1])
		if inside && crlf {
			l = strings.TrimSuffix(l, "\r")
		}
		d := diffLine{Text: textsafe.Line(l, 2000)}
		switch {
		case inside:
			if l[0] != '-' {
				d.New, newN, newLeft = newN, newN+1, newLeft-1
			}
			if l[0] != '+' {
				d.Old, oldN, oldLeft = oldN, oldN+1, oldLeft-1
			}
			d.Kind = map[byte]string{'+': "add", '-': "del", ' ': "ctx"}[l[0]]
		case strings.HasPrefix(l, "diff --git"), strings.HasPrefix(l, "+++ "), strings.HasPrefix(l, "--- "):
			d.Kind = "file"
		case strings.HasPrefix(l, "@@"):
			d.Kind = "hunk"
			oldLeft, newLeft = 0, 0
			if m := hunkHead.FindStringSubmatch(l); m != nil {
				oldN, oldLeft = hunkRange(m[1], m[2])
				newN, newLeft = hunkRange(m[3], m[4])
				break
			}
			fmt.Sscanf(l, "@@ -%d", &oldN)
			if i := strings.Index(l, " +"); i >= 0 {
				fmt.Sscanf(l[i:], " +%d", &newN)
			}
		case strings.HasPrefix(l, "+"):
			d.Kind, d.New = "add", newN
			newN++
		case strings.HasPrefix(l, "-"):
			d.Kind, d.Old = "del", oldN
			oldN++
		case strings.HasPrefix(l, " "):
			d.Kind, d.Old, d.New = "ctx", oldN, newN
			oldN++
			newN++
		default:
			d.Kind = "meta"
		}
		out = append(out, d)
	}
	return out, more
}

func (a *API) diff(w http.ResponseWriter, r *http.Request) {
	paths := r.URL.Query()["path"]
	d, err := a.o.App.AllChanges(r.Context(), paths)
	if err != nil {
		a.fail(w, err)
		return
	}
	lines, more := splitPatch(d.Patch)
	if d.Patch == "" {
		lines = []diffLine{}
	}
	type fileOut struct {
		Path    string `json:"path"`
		Added   int    `json:"added"`
		Deleted int    `json:"deleted"`
		Binary  bool   `json:"binary"`
		Large   bool   `json:"large"`
	}
	files := []fileOut{}
	for _, f := range d.Files {
		files = append(files, fileOut{textsafe.Line(f.Path, 0), f.Added, f.Deleted, f.Binary, f.Large})
	}
	if a.plain() {
		writeJSON(w, http.StatusOK, map[string]any{"places": placesOf(lines, d.Files), "more": more, "truncated": d.Truncated})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "lines": lines, "more": more, "truncated": d.Truncated})
}

type commitJSON struct {
	ID      string `json:"id"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	When    int64  `json:"when"`
	Mine    bool   `json:"mine"`    // of the one who works here
	Parents int    `json:"parents"` // more than one: two versions combined
	Waits   bool   `json:"waits"`   // GitHub does not have it
}

func commitOut(c gitop.Commit) commitJSON {
	return commitJSON{ID: c.ID, Short: short(c.ID), Subject: textsafe.Line(c.Subject, 600), Author: textsafe.Line(c.Author, 100), When: c.When, Parents: len(c.Parents)}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func intParam(r *http.Request, name string, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 1 {
		return def
	}
	return min(n, max)
}

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	l, err := a.o.App.History(r.Context(), "", intParam(r, "limit", 50, 500))
	if err != nil {
		a.fail(w, err)
		return
	}
	waits := map[string]bool{}
	// Without this the list says less, and nothing wrong.
	if ahead, err := a.o.App.NotUploaded(r.Context()); err == nil {
		for _, c := range ahead {
			waits[c.ID] = true
		}
	}
	cs := []commitJSON{}
	me := a.o.App.Me()
	for _, c := range l.Commits {
		o := commitOut(c)
		o.Waits = waits[c.ID]
		o.Mine = me != "" && c.Author == me
		if a.plain() {
			o.Short, o.Subject = "", plainSubject(o.Subject)
		}
		cs = append(cs, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"commits": cs, "more": l.More})
}

func (a *API) branches(w http.ResponseWriter, r *http.Request) {
	b, err := a.o.App.Branches(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	type branchJSON struct {
		Name    string `json:"name"`
		Remote  bool   `json:"remote"`
		Current bool   `json:"current"`
		Ahead   int    `json:"ahead"`
		Behind  int    `json:"behind"`
		Gone    bool   `json:"gone"`
		Head    string `json:"head"`
	}
	out := []branchJSON{}
	for _, x := range b.Branches {
		out = append(out, branchJSON{textsafe.Line(x.Name, 0), x.Remote, x.Current, x.Ahead, x.Behind, x.Gone, short(x.Head)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Current != out[j].Current {
			return out[i].Current
		}
		return !out[i].Remote && out[j].Remote
	})
	writeJSON(w, http.StatusOK, map[string]any{"branches": out, "default": textsafe.Line(b.Default, 200)})
}

// plainUndo is how to undo an operation with what the page has. For others
// the history says what can be undone, and here nothing: the commands that do
// it are not for a student.
var plainUndo = map[string]string{
	"discard":    "Gitbox made a copy first. It is one of the copies on this PC, with the same time.",
	"abort":      "Gitbox made a copy first. It is one of the copies on this PC, with the same time.",
	"bring-back": "Gitbox made a copy first. It is one of the copies on this PC, with the same time.",
	"upload":     "Others may already have it. To take a change back, change the files again, save a checkpoint and upload that.",
}

func (a *API) activity(w http.ResponseWriter, r *http.Request) {
	if a.o.Activity == nil {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []any{}, "unreadable": 0})
		return
	}
	es, bad, err := a.o.Activity(intParam(r, "limit", 100, 1000))
	if err != nil {
		a.fail(w, err)
		return
	}
	type entryJSON struct {
		Time       time.Time `json:"time"`
		Op         string    `json:"op"`
		Summary    string    `json:"summary"`
		Branch     string    `json:"branch,omitempty"`
		Files      []string  `json:"files"`
		MoreFiles  int       `json:"moreFiles,omitempty"`
		Where      string    `json:"where"`
		Remote     bool      `json:"remote"`
		Reversible string    `json:"reversible"`
		Undo       string    `json:"undo,omitempty"`
		Stopped    bool      `json:"stopped,omitempty"`
	}
	out := []entryJSON{}
	for _, e := range es {
		files := []string{}
		for _, f := range e.Files {
			files = append(files, textsafe.Line(f, 300))
		}
		sum, branch, undo := e.Summary, e.Branch, e.Undo
		if a.plain() {
			sum, branch, undo = app.Student(onGitHub.ReplaceAllString(sum, "GitHub's work")), "", plainUndo[e.Op]
		}
		out = append(out, entryJSON{e.Time, e.Op, textsafe.Line(sum, 400), textsafe.Line(branch, 200), files, e.MoreFiles,
			e.Where, e.Where == activity.GitHub, e.Reversible, textsafe.Line(undo, 400), e.Stopped})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out, "unreadable": bad})
}

// begin claims the one operation slot; false means it answered busy.
func (a *API) begin(w http.ResponseWriter, what string) bool {
	what = a.words(what)
	if !a.op.TryLock() {
		a.mu.Lock()
		busy := a.busy
		a.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"problem": problemJSON{What: "Another operation is still running: " + busy + ".",
			Next: "Wait for it to finish, then try again.", Do: app.StepAgain, Stands: true}})
		return false
	}
	a.mu.Lock()
	if a.ending {
		a.mu.Unlock()
		a.op.Unlock()
		refuse(w, http.StatusConflict, "The interface is stopping.", "")
		return false
	}
	a.busy = what
	a.runs.Add(1)
	a.publishLocked("busy", what)
	a.mu.Unlock()
	return true
}

func (a *API) finish() {
	a.mu.Lock()
	a.busy = ""
	a.seen.key = "" // it may have changed the history
	a.publishLocked("busy", "")
	a.mu.Unlock()
	a.runs.Done()
	a.op.Unlock()
}

// opContext is the API's: a sandbox is not torn down half-way because
// the tab that asked was reloaded.
func (a *API) opContext() context.Context { return a.ctx }

var opTitles = map[string]string{
	"save": "Save a checkpoint", "upload": "Upload to GitHub", "get": "Get the latest from GitHub",
	"discard": "Undo changes since the last checkpoint",
	"combine": "Combine your work with GitHub's", "abort": "Go back to before combining",
}

// planBusy says what is running while a review is read.
var planBusy = map[string]string{
	"save": "reading what the checkpoint would save", "upload": "reading what would be uploaded",
	"get": "getting ready to get the latest", "discard": "reading what would be undone",
	"combine": "reading what would be combined", "abort": "reading what would be undone",
}

// review is what the page shows before the user says yes.
type review struct {
	ID      string `json:"id"`
	Op      string `json:"op"`
	Title   string `json:"title"`
	Explain string `json:"explain,omitempty"`
	Lines   []Line `json:"lines"`
	// Input asks for a message (a checkpoint's), with a suggestion.
	Input   *string `json:"input,omitempty"`
	Yes     string  `json:"yes"`
	Danger  bool    `json:"danger,omitempty"`
	Network bool    `json:"network,omitempty"` // may ask the user to sign in to GitHub
	Command string  `json:"command,omitempty"`
	// Editor: the editor has unsaved files, which it can be asked to save
	// before this goes on.
	Editor bool `json:"editor,omitempty"`
	// Quick: there is nothing to decide, so the page carries it out at once
	// (W-04). Ask says what there is to decide; Leave are files that are
	// better left out, and Whole those that belong to it and are left out.
	Quick bool     `json:"quick"`
	Ask   []string `json:"ask,omitempty"`
	Leave []string `json:"leave,omitempty"`
	Whole []string `json:"whole,omitempty"`
}

func (a *API) plan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op    string   `json:"op"`
		Paths []string `json:"paths"`
	}
	if !decode(w, r, &in) {
		return
	}
	if _, ok := opTitles[in.Op]; !ok || (in.Op == "combine" || in.Op == "abort") && !a.managed() {
		refuse(w, http.StatusBadRequest, "Gitbox has no such operation here.", "")
		return
	}
	if len(in.Paths) > 10000 {
		refuse(w, http.StatusBadRequest, "Too many files were chosen at once.", "Choose fewer, or none to take every changed file.")
		return
	}
	if !a.begin(w, planBusy[in.Op]) {
		return
	}
	defer a.finish()
	ctx := a.opContext()
	a.mu.Lock()
	level, explain := a.level, a.o.Explain
	a.mu.Unlock()
	lab := a.labels(level, explain)[in.Op]
	rv := review{Op: in.Op, Title: opTitles[in.Op], Explain: lab.Explain, Command: lab.Command}
	var run func(ctx context.Context, text string) (*result, error)
	switch in.Op {
	case "save":
		p, err := a.o.App.PlanCheckpoint(ctx, in.Paths)
		if err != nil {
			a.fail(w, err)
			return
		}
		rv.Lines, rv.Yes = saveReview(p, a.plain()), lab.Label
		rv.Editor = a.o.Editor != nil && len(p.Editor.Unsaved) > 0
		rv.Ask, rv.Leave, rv.Whole = a.askSave(p)
		sug := textsafe.Line(p.Suggestion, 500)
		rv.Input = &sug
		run = func(ctx context.Context, text string) (*result, error) {
			saved, err := a.o.App.Checkpoint(ctx, p, text)
			if err != nil {
				return nil, err
			}
			return a.saved(ctx, saved, text), nil
		}
	case "upload":
		p, err := a.o.App.PlanUpload(ctx, false)
		if err != nil {
			a.fail(w, err)
			return
		}
		if len(p.Commits) == 0 && !p.New {
			a.fail(w, &app.Problem{Kind: app.ProblemInput, What: p.Branch + " has no checkpoints that GitHub does not have, as last checked.", Next: "Save a checkpoint first.", Step: app.StepSave})
			return
		}
		rv.Lines, rv.Network = uploadReview(p, a.o.Backup), true
		rv.Yes = fmt.Sprintf("%s %s", lab.Label, plural(len(p.Commits), "checkpoint"))
		run = func(ctx context.Context, _ string) (*result, error) {
			mv, err := a.o.App.Upload(ctx, p)
			if err != nil {
				return nil, err
			}
			r := &result{Said: "Uploaded " + plural(len(p.Commits), "checkpoint")}
			if !a.plain() {
				r.Said += "; GitHub now has " + textsafe.Line(mv.Branch, 200) + " at " + short(mv.New)
			}
			return r, nil
		}
	case "get":
		rv.Lines = []Line{
			say("strong", "Gets new checkpoints from GitHub onto the current branch."),
			say("second", "It only moves forward: when both sides have new work, or files have unsaved changes it would touch, it stops and changes nothing. A recovery snapshot of how things are now is kept first."),
		}
		rv.Yes, rv.Network = lab.Label, true
		run = func(ctx context.Context, _ string) (*result, error) {
			mv, l, err := a.o.App.GetLatestNow(ctx)
			if err != nil {
				return nil, err
			}
			return a.got(mv, l), nil
		}
	case "discard":
		p, err := a.o.App.PlanDiscard(ctx, in.Paths)
		if err != nil {
			a.fail(w, err)
			return
		}
		rv.Lines, rv.Yes, rv.Danger = discardReview(p), lab.Label, true
		run = func(ctx context.Context, _ string) (*result, error) {
			if _, err := a.o.App.Discard(ctx, p); err != nil {
				return nil, err
			}
			return &result{Said: "Undid the changes to " + plural(len(p.Files), "file"), Lines: []Line{
				say("second", "A recovery snapshot of them is kept; to get something back, open History, choose the newest one under Recovery snapshots, and restore it into a new folder.")}}, nil
		}
	case "combine":
		p, err := a.planCombine(ctx)
		if err != nil {
			a.fail(w, err)
			return
		}
		rv.Lines, rv.Yes = combineReview(p, a.plain()), lab.Label
		if lab.Explain != "" {
			rv.Explain = "Both you and GitHub have new checkpoints on " + textsafe.Line(p.Into, 200) + ". Combining puts them together on this computer; nothing is uploaded yet."
		}
		run = func(ctx context.Context, _ string) (*result, error) { return a.combine(ctx, p) }
	case "abort":
		rv.Lines, rv.Yes, rv.Danger = abortReview(), "Go back to before", true
		run = a.abort
	}
	rv.Lines, rv.Explain = a.lines(rv.Lines), a.words(rv.Explain)
	rv.Quick = a.quick(&rv, level)
	rv.ID = secret(16)
	a.mu.Lock()
	now := a.o.Now()
	for id, p := range a.plans {
		if now.Sub(p.made) > planTTL {
			delete(a.plans, id)
		}
	}
	a.plans[rv.ID] = &plan{op: in.Op, made: now, run: run}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, rv)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func verb(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return more
}

func commitLine(c gitop.Commit) Line {
	return Line{Kind: "commit", ID: short(c.ID), Text: textsafe.Line(c.Subject, 300)}
}

func fileName(f gitop.File) string {
	if f.Orig != "" {
		return textsafe.Line(f.Orig, 0) + " → " + textsafe.Line(f.Path, 0)
	}
	return textsafe.Line(f.Path, 0)
}

func saveReview(p *app.CheckpointPlan, plain bool) []Line {
	where := ", not on a branch"
	if p.Branch != "" {
		where = ", on branch " + textsafe.Line(p.Branch, 200)
	}
	if plain {
		where = ""
	}
	var r []Line
	if words := editorWords(p.Editor); len(words) > 0 {
		for _, w := range words {
			r = append(r, say("warn", w))
		}
		r = append(r, say("second", app.EditorOnly))
	}
	r = append(r, say("strong", fmt.Sprintf("It will save %s%s:", plural(len(p.Files), "file"), where)))
	for _, f := range p.Files {
		r = append(r, Line{Kind: "item", State: app.FileState(f), Text: fileName(f)})
	}
	if p.Diff != nil && len(p.Diff.Files) > 0 {
		added, deleted := 0, 0
		for _, d := range p.Diff.Files {
			added += d.Added
			deleted += d.Deleted
		}
		r = append(r, say("second", fmt.Sprintf("Changes to files Git already tracks: +%d −%d lines.", added, deleted)))
	}
	if len(p.New) > 0 {
		r = append(r, say("second", fmt.Sprintf("%s Git does not track yet will be added.", plural(len(p.New), "new file"))))
	}
	return r
}

func uploadReview(p *app.SyncPlan, backup *app.BackupLink) []Line {
	n := plural(len(p.Commits), "checkpoint")
	branch := textsafe.Line(p.Branch, 200)
	var r []Line
	if p.New {
		r = append(r, say("strong", branch+" is not on GitHub yet; uploading creates it with "+n+":"))
	} else {
		r = append(r, say("strong", "Uploading sends "+n+" on "+branch+" to GitHub:"))
	}
	for _, c := range p.Commits {
		r = append(r, commitLine(c))
	}
	if p.More {
		r = append(r, say("second", "And older ones."))
	}
	if p.Unsaved > 0 {
		r = append(r, say("second", backup.LeftOut(plural(p.Unsaved, "changed file"))))
	}
	r = append(r, say("second", "It is never forced: if GitHub has work this computer does not, nothing is uploaded."))
	return r
}

func discardReview(p *app.DiscardPlan) []Line {
	r := []Line{say("warn", fmt.Sprintf("This undoes every change to %s since the last checkpoint:", plural(len(p.Files), "file")))}
	for _, f := range p.Files {
		r = append(r, Line{Kind: "item", State: app.FileState(f), Text: fileName(f)})
	}
	if p.Untouched > 0 {
		r = append(r, say("second", plural(p.Untouched, "new file")+" Git does not track are left alone, because they were not chosen."))
	}
	r = append(r, say("second", "A recovery snapshot of the files as they are now is kept first."))
	return r
}

func (a *API) run(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	a.mu.Lock()
	p := a.plans[in.ID]
	if p != nil && p.op == "save" && strings.TrimSpace(in.Text) == "" {
		a.mu.Unlock()
		// The review stays: only the message is missing.
		refuse(w, http.StatusBadRequest, "A checkpoint needs a message.", "Say in a few words what changed.")
		return
	}
	a.mu.Unlock()
	old := func() {
		a.fail(w, &app.Problem{Kind: app.ProblemChanged, What: "That review is no longer current.", Next: "Look at it again; the workspace may have changed."})
	}
	if p == nil || a.o.Now().Sub(p.made) > planTTL {
		old()
		return
	}
	if !a.begin(w, strings.ToLower(opTitles[p.op][:1])+opTitles[p.op][1:]) {
		return // the review stays
	}
	defer a.finish()
	a.mu.Lock()
	p = a.plans[in.ID]
	delete(a.plans, in.ID) // a review is used once
	a.mu.Unlock()
	if p == nil { // used meanwhile
		old()
		return
	}
	res, err := p.run(a.opContext(), in.Text)
	a.asked(p.op, err)
	if hint := map[string]string{"save": uiview.HintCheckpoint, "upload": uiview.HintBackup}[p.op]; hint != "" && err == nil {
		a.sawHint(hint)
	}
	if err != nil {
		// Refused before anything was done, for want of a sign-in: the
		// review holds for after it. That nothing has changed since is
		// checked again then, as each time.
		var pr *app.Problem
		stands := errors.As(err, &pr) && (pr.Kind == app.ProblemNoIdentity || pr.Kind == app.ProblemSignIn)
		if stands {
			a.mu.Lock()
			p.made = a.o.Now()
			a.plans[in.ID] = p
			a.mu.Unlock()
		}
		a.failed(w, err, stands)
		return
	}
	a.tell(w, res)
}

// The recovery strip and its actions (view C), through the same
// functions as 'gitbox recover'.
type snapshotJSON struct {
	ID      string    `json:"id"`
	When    time.Time `json:"when"`
	Why     string    `json:"why"`
	Summary string    `json:"summary"`
	Usable  bool      `json:"usable"`
	Problem string    `json:"problem,omitempty"`
}

func (a *API) recovery(w http.ResponseWriter, r *http.Request) {
	if a.o.Recovery == nil {
		writeJSON(w, http.StatusOK, map[string]any{"snapshots": []any{}, "interrupted": []any{}, "outstanding": 0})
		return
	}
	st, err := a.o.Recovery.State()
	if err != nil {
		a.fail(w, err)
		return
	}
	snaps := []snapshotJSON{}
	for _, s := range st.Snapshots {
		snaps = append(snaps, snapshotJSON{textsafe.Line(s.ID, 80), s.When, textsafe.Line(a.words(s.Why), 200), textsafe.Line(a.words(s.Summary), 400), s.Usable, textsafe.Line(a.words(s.Problem), 400)})
	}
	inter := []string{}
	for _, l := range st.Interrupted {
		inter = append(inter, textsafe.Line(a.words(l), 400))
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps, "interrupted": inter, "outstanding": st.Outstanding()})
}

func (a *API) recoveryDetails(w http.ResponseWriter, r *http.Request) {
	if a.o.Recovery == nil {
		refuse(w, http.StatusNotFound, "This build has no such part.", "")
		return
	}
	lines, err := a.o.Recovery.Details(r.URL.Query().Get("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []string{}
	for _, l := range lines {
		out = append(out, textsafe.Line(a.words(l), 400))
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out})
}

func (a *API) recoveryRestore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) || a.o.Recovery == nil {
		if a.o.Recovery == nil {
			refuse(w, http.StatusNotFound, "This build has no such part.", "")
		}
		return
	}
	if !a.begin(w, "restoring a recovery snapshot") {
		return
	}
	defer a.finish()
	dest, err := a.o.Recovery.Restore(in.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines([]Line{
		say("ok", "Restored the snapshot into a new folder:"),
		{Kind: "path", Text: textsafe.Line(dest, 0)},
		say("second", "The workspace was not touched. Copy what you need from the folder."),
	})})
}

func (a *API) recoveryDiscard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID    string `json:"id"`
		Typed string `json:"typed"`
	}
	if !decode(w, r, &in) || a.o.Recovery == nil {
		if a.o.Recovery == nil {
			refuse(w, http.StatusNotFound, "This build has no such part.", "")
		}
		return
	}
	// The same confirmation as the terminal: the snapshot's id, typed.
	if in.ID == "" || strings.TrimSpace(in.Typed) != in.ID {
		refuse(w, http.StatusBadRequest, a.words("The snapshot was kept: the id typed does not match."), a.words("Type the snapshot's id exactly to discard it."))
		return
	}
	if !a.begin(w, "discarding a recovery snapshot") {
		return
	}
	defer a.finish()
	if err := a.o.Recovery.Discard(in.ID); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines([]Line{say("ok", "Discarded snapshot "+textsafe.Line(in.ID, 80)+". It cannot be brought back.")})})
}

func (a *API) diagnose(w http.ResponseWriter, r *http.Request) {
	if a.o.Diagnose == nil {
		refuse(w, http.StatusNotFound, "This build has no such part.", "")
		return
	}
	if !a.begin(w, "checking this computer again") {
		return
	}
	defer a.finish()
	lines, err := a.o.Diagnose()
	out := []string{}
	for _, l := range lines {
		out = append(out, textsafe.Line(l, 400))
	}
	res := map[string]any{"lines": out, "at": a.o.Now()}
	if err != nil {
		res["problem"] = textsafe.Line(err.Error(), 400)
	}
	writeJSON(w, http.StatusOK, res)
}

// unsavedFiles lists the files that are in no checkpoint.
func unsavedFiles(s *gitop.Status) []Line {
	n := len(s.Files)
	if n == 0 {
		return nil
	}
	lines := []Line{say("strong", plural(n, "file")+verb(n, " has", " have")+" changes not in a checkpoint:")}
	for i, f := range s.Files {
		if i == 20 {
			return append(lines, say("second", fmt.Sprintf("And %d more.", n-20)))
		}
		lines = append(lines, Line{Kind: "item", State: app.FileState(f), Text: fileName(f)})
	}
	return lines
}

// end stops the interface (view F). With confirm false it only says
// what is left on this computer and what ending does.
func (a *API) end(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm && a.o.Before != nil {
		if !a.begin(w, "looking at what GitHub has of your work") {
			return
		}
		defer a.finish()
		e := a.o.Before(a.opContext())
		lines := []Line{}
		for i, l := range e.Words {
			kind := "plain"
			if i == 0 && !e.Safe {
				kind = "strong"
			}
			lines = append(lines, say(kind, textsafe.Line(l, 1000)))
		}
		if !e.Safe {
			if s, err := a.o.App.Status(a.opContext()); err == nil {
				if files := unsavedFiles(s); len(files) > 0 {
					files[0] = say("second", "In no checkpoint yet:") // how many was said above
					lines = append(lines, files...)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines(lines), "title": textsafe.Line(e.Title, 200), "ask": !e.quiet(),
			"connect": e.Connect, "again": e.Again})
		return
	}
	if !in.Confirm {
		var lines []Line
		if a.o.App != nil {
			if !a.begin(w, "reading what is not saved") {
				return
			}
			s, err := a.o.App.Status(a.opContext())
			a.finish()
			switch {
			case err != nil:
				lines = append(lines, say("warn", "Gitbox could not read what is unsaved: "+textsafe.Line(err.Error(), 300)))
			default:
				if len(s.Files) > 0 {
					lines = append(lines, unsavedFiles(s)...)
				}
				if s.Ahead > 0 {
					lines = append(lines, say("strong", plural(s.Ahead, "checkpoint")+" on "+textsafe.Line(s.Branch, 200)+verb(s.Ahead, " is", " are")+" not uploaded."))
				}
				whole := 0
				if fresh(s) {
					whole = 1
					lines = append(lines, say("strong", "The branch "+textsafe.Line(s.Branch, 200)+" is not uploaded."))
				}
				if len(lines) > 0 {
					one := len(s.Files)+s.Ahead+whole == 1
					stay := "They stay in the workspace on this computer; ending the interface does not touch them. Each operation's sandbox is already gone."
					if a.managed() {
						stay = "They stay in the project's folder on this computer, and Gitbox makes a last recovery copy of them."
					}
					if one {
						stay = strings.NewReplacer("They stay", "It stays", " them.", " it.").Replace(stay)
					}
					lines = append(lines, say("second", stay))
				}
			}
		}
		if len(lines) == 0 {
			all := "Nothing is unsaved."
			if a.managed() { // the editor may have more, and GitHub less
				all = "Every change that is saved in the project's folder is in a checkpoint."
			}
			lines = append(lines, say("ok", all))
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines(lines)})
		return
	}
	a.mu.Lock()
	if a.ending {
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ending": true})
		return
	}
	busy := a.busy
	a.ending = true
	a.publishLocked("ending", true)
	a.mu.Unlock()
	steps := []map[string]string{}
	if busy != "" {
		stop := "Stop what is running (" + busy + ") and take its sandbox apart"
		if a.managed() {
			stop = "Let Git finish what is running (" + busy + ")"
		}
		steps = append(steps, map[string]string{"name": stop, "state": "PENDING"})
	}
	steps = append(steps, map[string]string{"name": "Stop answering on this address", "state": "PENDING"})
	if !a.managed() { // to a student, "the sign-in file" is their GitHub sign-in
		steps = append(steps, map[string]string{"name": "Remove the sign-in file and the interface's private directory", "state": "PENDING"})
	}
	last, safe := []Line{}, false
	if a.o.Last != nil {
		var words []string
		words, safe = a.o.Last(a.ctx)
		for i, l := range words {
			kind := "plain"
			switch {
			case i == 0 && safe:
				kind = "ok"
			case i == 0:
				kind = "danger"
			}
			last = append(last, say(kind, textsafe.Line(l, 1000)))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ending": true, "steps": steps, "last": a.lines(last), "safe": safe})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if a.o.End != nil {
		go a.o.End()
	}
}

type databaseJSON struct {
	Path  string `json:"path"`
	Words string `json:"words"`
	Do    string `json:"do"` // the button's words
	Here  bool   `json:"here"`
}

// databases lists the project's databases.
func (a *API) databases(w http.ResponseWriter, r *http.Request) {
	out := []databaseJSON{}
	if a.o.Databases != nil {
		all, err := a.o.Databases.List(r.Context())
		if err != nil {
			a.fail(w, err)
			return
		}
		for _, d := range all {
			// A name that cannot be shown as it is would not be the
			// one that comes back.
			if textsafe.Line(d.Path, 0) == d.Path {
				out = append(out, databaseJSON{Path: d.Path, Words: textsafe.Line(d.Words(), 1000), Do: textsafe.Line(d.Do(), 200), Here: d.Here})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"databases": out})
}

// database copies one, or makes one from its copy.
func (a *API) database(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Make bool   `json:"make"`
	}
	if !decode(w, r, &in) {
		return
	}
	if a.o.Databases == nil {
		refuse(w, http.StatusNotFound, "This project has no databases that Gitbox can copy.", "")
		return
	}
	what, do := "copying a database", a.o.Databases.Copy
	if in.Make {
		what, do = "making a database", a.o.Databases.Make
	}
	if !a.begin(w, what) {
		return
	}
	defer a.finish()
	if err := do(a.opContext(), in.Path); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// remove says what taking the project off this PC means, or does it. The
// page then ends the session.
func (a *API) remove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if a.o.Removal == nil {
		refuse(w, http.StatusNotFound, "Gitbox cannot remove this project.", "")
		return
	}
	what := "looking at what a removal takes away"
	if in.Confirm {
		what = "removing the project"
	}
	if !a.begin(w, what) {
		return
	}
	defer a.finish()
	if in.Confirm {
		if err := a.o.Removal.Remove(a.opContext()); err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"removed": true})
		return
	}
	rm, err := a.o.Removal.Look(a.opContext())
	if err != nil {
		a.fail(w, err)
		return
	}
	lines := []Line{}
	for i, p := range rm.Parts() {
		kind := "plain"
		switch {
		case p.Lost:
			kind = "warn"
		case i == 0:
			kind = "ok"
		}
		lines = append(lines, say(kind, textsafe.Line(p.Text, 1000)))
		for _, it := range p.Items {
			lines = append(lines, say("path", textsafe.Line(it, 500)))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": a.lines(lines), "risky": rm.Risky()})
}

// plain is whether the page is read by a student who may never have used
// Git: the beginner level in Managed Mode.
func (a *API) plain() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.managed() && a.level == config.Beginner
}

// words is one of Gitbox's own sentences as this reader gets it.
func (a *API) words(s string) string {
	if a.plain() {
		return app.Student(s)
	}
	return s
}

// lines is words for lines; names of files and checkpoints stay.
func (a *API) lines(ls []Line) []Line {
	if !a.plain() {
		return ls
	}
	out := make([]Line, len(ls))
	for i, l := range ls {
		switch l.Kind {
		case "item":
			l.State = plainState(l.State)
		case "commit":
			l.ID, l.Text = "", plainSubject(l.Text)
		case "path":
		default:
			l.Text = app.Student(l.Text)
		}
		out[i] = l
	}
	return out
}

// plainState is app.FileState without the index, which a student has no use
// for: a checkpoint takes the files as they are.
func plainState(s string) string {
	s, _, _ = strings.Cut(s, ",")
	switch s {
	case "modified", "type changed":
		return "changed"
	case "added":
		return "new"
	case "conflict":
		return "two versions"
	}
	return s
}

// plainSubject is a checkpoint's message, but for the ones that Git writes.
var onGitHub = regexp.MustCompile(`\borigin/\S+`) // GitHub's copy of a branch

func plainSubject(s string) string {
	if strings.HasPrefix(s, "Merge remote-tracking branch ") || strings.HasPrefix(s, "Merge branch ") {
		return "Combined two versions"
	}
	return s
}

// managed is Managed Mode on Windows, which has no sandbox.
func (a *API) managed() bool { return a.o.Trusted != nil && a.o.Trusted.Managed }

// editCommand is shown only as it is: a command the page had to change
// to show safely would not be the command.
func trustedOut(t *uiview.Trusted) any {
	if t == nil {
		return nil
	}
	facts := []string{}
	for _, f := range t.Facts {
		facts = append(facts, textsafe.Line(f, 300))
	}
	return map[string]any{"path": textsafe.Line(t.Path, 500), "facts": facts, "name": t.Name(), "git": t.GitRuns(), "managed": t.Managed}
}

func editCommand(c string) string {
	if c == "" || len(c) > 2000 || textsafe.Line(c, 0) != c {
		return ""
	}
	return c
}

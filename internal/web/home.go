package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Home is the page before a project is open (Managed Mode; S-01, D-088): the
// projects on this PC, and a way to one that is not here yet. It serves
// /api/ behind the Server's checks until a project is open, whose API then
// takes its place at the same address. It opens nothing by itself.

// What a row of Home can be.
const (
	HomeReading = "reading" // Gitbox is still looking at it
	HomeReady   = "ready"
	HomeOpen    = "open" // in another window of Gitbox's
	HomeGone    = "gone" // its folder is not there any more
	HomeBroken  = "broken"
)

// HomeRow is a project on this PC.
type HomeRow struct {
	ID    string `json:"id"`
	Repo  string `json:"repo"`
	Name  string `json:"name"`  // the project's own, without its owner
	Where string `json:"where"` // what tells two of one name apart, or ""
	Words string `json:"words"` // whose it is and whether GitHub has it
	State string `json:"state"`
	// Mine: the account that is signed in used it last.
	Mine bool `json:"mine"`
}

// HomeRepos are the account's projects on GitHub that Gitbox may open.
type HomeRepos struct {
	Repos []HomeRepo
	All   bool // it may open all of the account's own, also those made later
}

// HomeRepo is one of them: OWNER/REPO, and whether it has no files yet.
type HomeRepo struct {
	Name  string `json:"name"`
	Empty bool   `json:"empty"`
}

// HomeOptions are what the command line hands Home.
type HomeOptions struct {
	Version string
	// Rows are the projects, at once; Look reads one of them, which takes
	// longer. account is who is signed in, "" for nobody.
	Rows func() ([]HomeRow, error)
	Look func(ctx context.Context, row HomeRow, account string) HomeRow
	// Repo is the OWNER/REPO in what was typed or pasted, or "".
	Repo func(typed string) string
	// Show has the Gitbox in which a project is open show its page again.
	// Home is not needed after that, and ends.
	Show func(ctx context.Context, id string) error
	// SignIn, Later and SignOut are for GitHub, before a project is chosen;
	// nil where that cannot be. SignIn gives "" when the user does not want to
	// now. Repos are the projects the account reaches.
	SignIn  func(ctx context.Context) (account string, err error)
	Later   func()
	SignOut func(ctx context.Context) error // Gitbox calls SignedOut before it returns
	Repos   func(ctx context.Context) (HomeRepos, error)
	// Browse opens SignInPage in the user's browser.
	Browse func() error
	// Theme is "light", "dark" or "" for what Windows has.
	Theme func() string
	// End stops Gitbox; it is called after the answer that says so.
	End func()
}

// Choice is what the user wants opened: a project on this PC by its ID, or
// one of GitHub's. Ctx ends when they stop it.
type Choice struct {
	ID, Repo string
	// Folder, if it is not "", is one of the student's that goes into Repo,
	// which is empty. Home knows it from the look; the page never says it.
	Folder string
	Ctx    context.Context
}

// homeDoing is what Home is busy with.
type homeDoing struct {
	What  string `json:"what"` // "open", "get" or "show"
	ID    string `json:"id"`   // the row, or ""
	Name  string `json:"name"`
	Said  string `json:"said"`
	Stop  bool   `json:"stop"` // it can be stopped
	Bytes int64  `json:"bytes"`
}

// Home serves the page before a project is open.
type Home struct {
	o      HomeOptions
	ctx    context.Context
	chosen chan Choice
	runs   sync.WaitGroup
	// looking is held while projects are read.
	looking sync.Mutex

	mu       sync.Mutex
	noLook   context.CancelFunc
	subs     map[chan event]bool
	rows     []HomeRow
	reading  bool
	unread   string // why the projects could not be listed
	account  string
	repos    HomeRepos
	reposWhy string // why they could not be read
	listing  bool
	signIn   *SignInCode
	signing  int     // sign-ins under way: a new code begins before the old one is gone
	wanted   *Choice // what waits for the sign-in
	doing    *homeDoing
	stop     context.CancelFunc // ends doing
	problem  *problemJSON
	told     string
	notes    []string
	over     bool // a project has taken its place, or Gitbox ends
	lastSent time.Time
	soon     bool // the page hears of it in a moment
}

// NewHome returns Home, which starts to read the projects.
func NewHome(ctx context.Context, o HomeOptions) *Home {
	h := &Home{o: o, ctx: ctx, chosen: make(chan Choice, 1), subs: map[chan event]bool{}}
	h.Refresh()
	return h
}

// Chosen gives what the user wants opened, one at a time: Failed or Opened
// has to follow.
func (h *Home) Chosen() <-chan Choice { return h.chosen }

// Wait waits for what Home does beside its requests.
func (h *Home) Wait() { h.runs.Wait() }

// Refresh reads the projects again.
func (h *Home) Refresh() {
	rows, err := h.o.Rows()
	h.mu.Lock()
	h.unread = ""
	if err != nil {
		h.unread = textsafe.Line(err.Error(), 400)
	}
	for i := range rows {
		rows[i] = cleanRow(rows[i])
	}
	h.rows, h.reading = rows, len(rows) > 0
	who := h.account
	if h.noLook != nil {
		h.noLook() // an earlier look is of no use any more
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.noLook = cancel
	h.tellLocked()
	h.mu.Unlock()
	if len(rows) == 0 {
		return
	}
	rows = append([]HomeRow{}, rows...)
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		h.looking.Lock()
		defer h.looking.Unlock()
		for i, r := range rows {
			r = cleanRow(h.o.Look(ctx, r, who))
			h.mu.Lock()
			if ctx.Err() != nil {
				h.mu.Unlock()
				return
			}
			if i < len(h.rows) && h.rows[i].ID == r.ID {
				h.rows[i] = r
			}
			h.reading = i < len(rows)-1
			h.tellLocked()
			h.mu.Unlock()
		}
	}()
}

// Still waits until Home looks at no project: a look keeps it from being
// opened.
func (h *Home) Still() {
	h.looking.Lock()
	h.looking.Unlock() //nolint:staticcheck // only the wait
}

func cleanRow(r HomeRow) HomeRow {
	r.ID, r.Repo, r.Name = textsafe.Line(r.ID, 80), textsafe.Line(r.Repo, 200), textsafe.Line(r.Name, 200)
	r.Where, r.Words = textsafe.Line(r.Where, 0), textsafe.Line(r.Words, 1000)
	return r
}

// Doing says how far the opening is: said in words, and whether the user can
// still stop it.
func (h *Home) Doing(said string, stop bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing != nil {
		h.doing.Said, h.doing.Stop = said, stop
		h.tellLocked()
	}
}

// Progress is how many bytes of a download have come. The page hears of it
// four times a second at most.
func (h *Home) Progress(n int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing == nil {
		return
	}
	h.doing.Bytes = n
	h.tellSoonLocked()
}

// Count says how far something with many steps is, which can be stopped. The
// page hears of it as often as of a download.
func (h *Home) Count(said string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing == nil {
		return
	}
	h.doing.Said, h.doing.Stop = said, true
	h.tellSoonLocked()
}

func (h *Home) tellSoonLocked() {
	if wait := 250*time.Millisecond - time.Since(h.lastSent); wait <= 0 {
		h.tellLocked()
	} else if !h.soon { // the last amount must not be the one that is left out
		h.soon = true
		time.AfterFunc(wait, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.soon = false
			h.tellLocked()
		})
	}
}

// Failed ends what was chosen: Home is there again, with why. A nil err is
// that the user stopped it.
func (h *Home) Failed(err error) {
	h.mu.Lock()
	h.told = ""
	if err == nil {
		h.told = "Stopped. Nothing was downloaded, and no folder is left behind."
		if h.doing != nil && h.doing.What != "get" {
			h.told = "Stopped. Nothing was opened."
		}
		h.problem = nil
	} else {
		h.problem = homeProblem(err)
	}
	h.endLocked()
	h.signIn = nil
	h.mu.Unlock()
	h.Refresh()
}

func homeProblem(err error) *problemJSON {
	var p *app.Problem
	if errors.As(app.InWords(err), &p) {
		details := p.Details
		if details == "" && p.Err != nil {
			details = p.Err.Error()
		}
		return &problemJSON{What: line(app.Student(p.What)), Safe: line(app.Student(p.Safe)), Next: line(app.Student(p.Next)), Details: textsafe.Text(details, 2000, ""), Ask: textsafe.Text(p.Ask, 1000, "")}
	}
	return &problemJSON{What: "Gitbox could not open the project.", Safe: "Your files are as they were.", Next: "Try again. If it happens again, show the details to somebody who can help.",
		Details: textsafe.Text(err.Error(), 2000, "")}
}

func line(s string) string { return textsafe.Line(s, 600) }

func (h *Home) endLocked() {
	if h.stop != nil {
		h.stop()
	}
	h.doing, h.stop = nil, nil
}

// Opened tells the page that the project's own page is at this address now:
// call it once the Server has the project's API.
func (h *Home) Opened() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.over = true
	h.endLocked()
	h.publishLocked("opened", true)
}

// ShowSignIn shows a sign-in code while a download waits for it; nil takes
// it away.
func (h *Home) ShowSignIn(c *SignInCode) {
	if c != nil {
		c = &SignInCode{URI: textsafe.Line(c.URI, 200), Code: textsafe.Line(c.Code, 40), Expires: c.Expires, Why: line(c.Why)}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.signIn = c
	h.publishLocked("signin", c)
}

// SignedIn says whose sign-in is there after a project was not opened, "" for
// nobody's.
func (h *Home) SignedIn(who string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if who = textsafe.Line(who, 100); who == h.account {
		return
	}
	if h.account = who; who == "" {
		h.repos, h.reposWhy = HomeRepos{}, ""
	}
	h.publishLocked("backup", h.backupLocked())
	h.tellLocked()
}

// SignedOut says that the sign-in is gone, and why.
func (h *Home) SignedOut(why string) {
	h.mu.Lock()
	h.account, h.repos, h.reposWhy, h.told = "", HomeRepos{}, "", line(why)
	h.publishLocked("backup", h.backupLocked())
	h.mu.Unlock()
	h.Refresh()
}

// Theme is what the Server puts into the page it sends.
func (h *Home) Theme() string {
	if h.o.Theme == nil {
		return ""
	}
	return h.o.Theme()
}

func (h *Home) publishLocked(kind string, data any) {
	for ch := range h.subs {
		select {
		case ch <- event{kind, data}:
		default:
		}
	}
}

func (h *Home) tellLocked() {
	h.lastSent = time.Now()
	h.publishLocked("home", h.outLocked())
}

func (h *Home) outLocked() map[string]any {
	rows := make([]map[string]any, 0, len(h.rows))
	for i, r := range h.rows {
		act := map[string]string{HomeReading: "Open", HomeReady: "Open", HomeOpen: "Show it", HomeGone: "Get it again"}[r.State]
		rows = append(rows, map[string]any{"id": r.ID, "repo": r.Repo, "name": r.Name, "where": r.Where, "words": r.Words, "state": r.State, "act": act, "main": i == h.mainLocked()})
	}
	var doing *homeDoing
	if h.doing != nil {
		d := *h.doing
		doing = &d
	}
	return map[string]any{
		"rows": rows, "reading": h.reading, "unread": h.unread,
		"account": h.account, "canSign": h.o.SignIn != nil, "signing": h.signing > 0,
		"repos": h.missingLocked(), "reposWhy": h.reposWhy, "listing": h.listing,
		"doing": doing, "problem": h.problem, "told": h.told,
	}
}

// mainLocked is the row with the main button: one that is open already, or
// the one that whoever is signed in used last. With nobody signed in there
// is none, as whoever sits here may be somebody else (WINDOWS.md §10, S5).
func (h *Home) mainLocked() int {
	for i, r := range h.rows {
		if r.State == HomeOpen {
			return i
		}
	}
	for i, r := range h.rows {
		if r.Mine && r.State == HomeReady {
			return i
		}
	}
	return -1
}

// missingLocked are the account's projects that are not on this PC.
func (h *Home) missingLocked() []HomeRepo {
	here := map[string]bool{}
	for _, r := range h.rows {
		here[strings.ToLower(r.Repo)] = r.State != HomeGone
	}
	out := []HomeRepo{}
	for _, r := range h.repos.Repos {
		if !here[strings.ToLower(r.Name)] {
			out = append(out, r)
		}
	}
	return out
}

// ServeHTTP routes /api/ while Home is shown.
func (h *Home) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	type route struct {
		method string
		h      func(http.ResponseWriter, *http.Request)
	}
	routes := map[string]route{
		"state":          {"GET", h.state},
		"events":         {"GET", h.events},
		"home/open":      {"POST", h.open},
		"home/get":       {"POST", h.get},
		"home/show":      {"POST", h.show},
		"home/stop":      {"POST", h.stopIt},
		"home/refresh":   {"POST", h.again},
		"backup/signin":  {"POST", h.connect},
		"backup/later":   {"POST", h.later},
		"backup/signout": {"POST", h.disconnect},
		"backup/browse":  {"POST", h.browse},
		"end":            {"POST", h.end},
	}
	rt, ok := routes[path]
	if !ok {
		refuse(w, http.StatusConflict, "No project is open.", "Choose one first.")
		return
	}
	if r.Method != rt.method && !(rt.method == "GET" && r.Method == http.MethodHead) {
		w.Header().Set("Allow", rt.method)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	}
	rt.h(w, r)
}

func (h *Home) state(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"home": h.outLocked(), "repo": "Gitbox", "version": textsafe.Line(h.o.Version, 80), "level": "beginner", "plain": true, "levelChosen": true,
		"trusted": map[string]any{"managed": true}, "blocked": []string{}, "notes": append([]string{}, h.notes...), "signIn": h.signIn, "browse": h.o.Browse != nil,
		"theme": h.Theme(), "backup": h.backupLocked(), "stopped": problemJSON{What: "Gitbox is closed", Safe: "Your files are on this PC.", Next: "To go on, open Gitbox from the Start menu. It opens a new page."},
	})
}

// backupLocked is what the sign-in's view needs of a backup before there is a
// project to back up.
func (h *Home) backupLocked() any {
	if h.o.SignIn == nil {
		return nil
	}
	return map[string]any{"account": h.account, "signOut": h.account != "", "signIn": h.account == "", "earlier": []any{}, "words": []string{}, "stopped": "",
		"explain": "While a project is open, Gitbox backs up your work to GitHub every few minutes. Everybody who can open the project there can see the backup."}
}

func (h *Home) events(w http.ResponseWriter, r *http.Request) {
	ch := make(chan event, 64)
	h.mu.Lock()
	h.subs[ch] = true
	first := h.outLocked()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}()
	ch <- event{"home", first} // what came before the page listened
	stream(w, r, ch, h.ctx.Done())
}

// begin takes a choice, unless there is one already.
func (h *Home) begin(d homeDoing) (context.Context, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over || h.doing != nil {
		return nil, false
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.doing, h.stop, h.problem, h.told = &d, cancel, nil, ""
	if h.noLook != nil {
		h.noLook()
	}
	h.tellLocked()
	return ctx, true
}

func (h *Home) row(id string) *HomeRow {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.rows {
		if r.ID == id && id != "" {
			return &r
		}
	}
	return nil
}

type homeID struct {
	ID string `json:"id"`
}

func (h *Home) open(w http.ResponseWriter, r *http.Request) {
	var in homeID
	if !decode(w, r, &in) {
		return
	}
	p := h.row(in.ID)
	if p == nil {
		refuse(w, http.StatusConflict, "That project is not in the list any more.", "Choose another one.")
		return
	}
	c, d := Choice{ID: p.ID}, homeDoing{What: "open", ID: p.ID, Name: p.Name, Said: "Opening " + p.Name + "."}
	if p.State == HomeGone {
		c, d = getting(p.Repo)
		d.ID = p.ID
	}
	if c.Repo != "" && h.needsSignIn(c) {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	if !h.choose(c, d) {
		taken(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func taken(w http.ResponseWriter) {
	refuse(w, http.StatusConflict, "Gitbox is opening a project already.", "Wait until it is open, or stop it.")
}

func (h *Home) choose(c Choice, d homeDoing) bool {
	ctx, ok := h.begin(d)
	if ok {
		c.Ctx = ctx
		h.chosen <- c // never full: begin lets one in at a time
	}
	return ok
}

// getting is the download of repo, in words.
func getting(repo string) (Choice, homeDoing) {
	name := textsafe.Line(repo[strings.Index(repo, "/")+1:], 200)
	return Choice{Repo: repo}, homeDoing{What: "get", Name: name, Said: "Getting " + name + " from GitHub.", Stop: true}
}

// needsSignIn starts a sign-in that c waits for, if nobody is signed in: the
// checkpoints need a name, and most projects are not for everyone to see.
func (h *Home) needsSignIn(c Choice) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.o.SignIn == nil || h.account != "" || h.over || h.doing != nil {
		return false
	}
	h.wanted = &c
	h.connectLocked()
	return true
}

func (h *Home) get(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address string `json:"address"`
	}
	if !decode(w, r, &in) {
		return
	}
	typed := strings.TrimSpace(in.Address)
	repo := h.o.Repo(typed)
	if repo == "" {
		if typed == "" {
			refuse(w, http.StatusConflict, "There is no address yet.", "Paste the address of your project, such as github.com/octo/StudentWeb.")
			return
		}
		refuse(w, http.StatusConflict, "\u201c"+textsafe.Line(typed, 120)+"\u201d is not the address of a project on GitHub.",
			"Open the project on github.com and copy the address from the top of the browser. It looks like github.com/octo/StudentWeb.")
		return
	}
	h.mu.Lock()
	here := ""
	for _, p := range h.rows {
		if strings.EqualFold(p.Repo, repo) && p.State != HomeGone {
			here = p.Name
		}
	}
	h.mu.Unlock()
	if here != "" {
		refuse(w, http.StatusConflict, textsafe.Line(here, 200)+" is on this PC already.", "Open it from the list.")
		return
	}
	c, d := getting(repo)
	if !h.needsSignIn(c) && !h.choose(c, d) {
		taken(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// show brings the page back of the Gitbox in which the project is open.
func (h *Home) show(w http.ResponseWriter, r *http.Request) {
	var in homeID
	if !decode(w, r, &in) {
		return
	}
	p := h.row(in.ID)
	if p == nil || h.o.Show == nil {
		refuse(w, http.StatusConflict, "That project is not in the list any more.", "Choose another one.")
		return
	}
	ctx, ok := h.begin(homeDoing{What: "show", ID: p.ID, Name: p.Name, Said: "Showing " + p.Name + "."})
	if !ok {
		taken(w)
		return
	}
	if err := h.o.Show(ctx, p.ID); err != nil {
		h.mu.Lock()
		h.endLocked()
		h.tellLocked()
		h.mu.Unlock()
		h.Refresh() // it may have ended just now
		refuse(w, http.StatusConflict, "The window in which "+p.Name+" is open did not answer.", "Try again in a moment. If the list says it is not open any more, open it from here.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shown": p.Name})
	h.finish(w)
}

func (h *Home) finish(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	h.mu.Lock()
	h.over = true
	h.endLocked()
	h.mu.Unlock()
	if h.o.End != nil {
		go h.o.End()
	}
}

func (h *Home) stopIt(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	if h.doing != nil && h.stop != nil && h.doing.Stop {
		h.doing.Said, h.doing.Stop = "Stopping.", false
		h.stop()
		h.tellLocked()
	}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (h *Home) again(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	h.problem, h.told = nil, ""
	more := h.account != "" && h.o.Repos != nil && !h.listing
	h.listing = h.listing || more
	if more {
		h.runs.Add(1)
	}
	h.mu.Unlock()
	h.Refresh()
	if more {
		go func() { defer h.runs.Done(); h.list() }()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// connect signs in to GitHub, and answers at once: the code comes with the
// events. The account's projects are read after it.
func (h *Home) connect(w http.ResponseWriter, _ *http.Request) {
	if h.o.SignIn == nil { // whoever installed Gitbox gave it no app
		refuse(w, http.StatusNotFound, "Gitbox is not set up to sign in to GitHub on this PC.", "Paste the address of your project instead.")
		return
	}
	h.mu.Lock()
	if !h.over && h.account == "" {
		h.connectLocked()
	}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (h *Home) connectLocked() {
	h.signing++
	h.problem, h.told = nil, ""
	h.tellLocked()
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		who, err := h.o.SignIn(h.ctx)
		h.mu.Lock()
		h.signing--
		if err != nil || who == "" {
			if err != nil && h.ctx.Err() == nil {
				h.wanted = nil
				h.publishLocked("signinfailed", homeProblem(err))
			}
			h.tellLocked()
			h.mu.Unlock()
			return
		}
		wanted := h.wanted
		h.account, h.wanted, h.listing = textsafe.Line(who, 100), nil, h.o.Repos != nil
		h.publishLocked("backup", h.backupLocked())
		h.mu.Unlock()
		if wanted != nil {
			_, d := getting(wanted.Repo)
			h.choose(*wanted, d)
			return
		}
		h.Refresh()
		h.list()
	}()
}

// list reads which projects the account reaches.
func (h *Home) list() {
	if h.o.Repos == nil {
		return
	}
	repos, err := h.o.Repos(h.ctx)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listing, h.repos, h.reposWhy = false, HomeRepos{All: repos.All}, ""
	if err != nil {
		h.reposWhy = line(err.Error())
	}
	for _, r := range repos.Repos {
		if h.o.Repo(r.Name) == r.Name { // a name that could not be opened is no choice
			h.repos.Repos = append(h.repos.Repos, r)
		}
	}
	h.tellLocked()
}

// later is "Not now", or with renew only the end of one code before another.
func (h *Home) later(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Renew bool `json:"renew"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Renew {
		h.mu.Lock()
		h.wanted = nil
		h.mu.Unlock()
	}
	if h.o.Later != nil {
		h.o.Later()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (h *Home) disconnect(w http.ResponseWriter, r *http.Request) {
	if h.o.SignOut == nil {
		refuse(w, http.StatusNotFound, "Nobody is signed in to GitHub here.", "")
		return
	}
	if err := h.o.SignOut(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"problem": homeProblem(err)})
		return
	}
	h.mu.Lock()
	b := h.backupLocked()
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"backup": b})
}

func (h *Home) end(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	h.mu.Lock()
	h.publishLocked("ending", true)
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ending": true})
	h.finish(w)
}

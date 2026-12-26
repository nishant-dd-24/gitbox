package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/qr"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// Home leads a folder of the student's to GitHub (S-06): it is chosen and
// looked at, GitHub makes an empty project for it, and Gitbox is let in
// there. The page sends words only. The folder's path and GitHub's addresses
// stay here.

// HomeFolder is a chosen folder in words. Its path is shown and never read
// back.
type HomeFolder struct {
	Folder    string   `json:"folder"`
	Name      string   `json:"name"`  // for the project on GitHub
	Files     int      `json:"files"` // that go there
	Bytes     int64    `json:"bytes"`
	Solutions []string `json:"solutions"`
	Project   bool     `json:"project"` // something of Visual Studio's is in it
	Above     string   `json:"above"`   // the folder above, if only that one has the solution
	History   bool     `json:"history"` // it has a history of Git's
	Ignores   bool     `json:"ignores"` // it has a .gitignore of its own
	// These stay out of GitHub.
	Secrets   []string `json:"secrets"`
	Large     []string `json:"large"`
	Links     []string `json:"links"`
	Databases []string `json:"databases"`
	Machine   []string `json:"machine"`
	// With one of these it cannot be copied yet.
	Unsaved []string `json:"unsaved"`
	Held    []string `json:"held"`
}

// ErrNotAsked is that GitHub was not asked for the projects, as something
// else goes first. It is no trouble.
var ErrNotAsked = errors.New("GitHub was not asked for the projects")

// The stages of a folder, or of a new project, on its way.
const (
	placeLook  = "look"  // the folder was looked at
	placeMake  = "make"  // the student makes an empty project on GitHub
	placeAllow = "allow" // they let Gitbox into it
	placeWait  = "wait"  // Gitbox is let in everywhere, and it has to appear
	placeWhich = "which" // new ones appeared, and one has to be chosen
)

// While it waits, Home asks GitHub that often, for that long.
const (
	placeEvery = 5 * time.Second
	placeFor   = 15 * time.Minute
)

// placing is what is on its way. mu of Home guards it.
type placing struct {
	stage string
	seen  *HomeFolder // nil for a new project without a folder
	path  string      // the folder's, as it is
	above string
	base  string // the name that was wanted
	name  string // the free one that is proposed
	into  string // OWNER/REPO of an empty project that is there already, or ""
	goes  string // the one it is being copied into

	had     map[string]bool // the projects before the new one, in small letters
	fresh   []HomeRepo      // those that appeared since
	page    homeLink        // where the project is made
	waiting bool            // Home looks by itself
	why     string          // why the last look gave nothing
	stop    context.CancelFunc
}

// homeLink is a page of GitHub's, with the picture that leads a phone to it.
type homeLink struct {
	Address string `json:"address"`
	Path    string `json:"path"`
	Size    int    `json:"size"`
}

func linkTo(address string) homeLink {
	l := homeLink{Address: address}
	if c, err := qr.Encode(address); err == nil { // else there are the words
		l.Path, l.Size = c.Path(), c.Size+8
	}
	return l
}

func (p *placing) out(allow homeLink) map[string]any {
	if p == nil {
		return nil
	}
	return map[string]any{"stage": p.stage, "folder": p.seen, "name": p.name, "into": p.into, "fresh": append([]HomeRepo{}, p.fresh...),
		"waiting": p.waiting, "why": p.why, "new": p.page, "allow": allow}
}

func cleanFolder(f HomeFolder) *HomeFolder {
	f.Folder, f.Name, f.Above = textsafe.Line(f.Folder, 0), textsafe.Line(f.Name, 200), textsafe.Line(f.Above, 0)
	for _, l := range []*[]string{&f.Solutions, &f.Secrets, &f.Large, &f.Links, &f.Databases, &f.Machine, &f.Unsaved, &f.Held} {
		out := make([]string, 0, len(*l))
		for _, s := range *l {
			out = append(out, textsafe.Line(s, 0))
		}
		*l = out
	}
	return &f
}

// unplaceLocked forgets what is on its way, and ends the looking for it.
func (h *Home) unplaceLocked() {
	if h.placing != nil && h.placing.stop != nil {
		h.placing.stop()
	}
	h.placing = nil
	if d := h.doing; d != nil && (d.What == "pick" || d.What == "look" || d.What == "list") {
		h.stop()
	}
}

// unplace is unplaceLocked for another project that is about to be opened.
func (h *Home) unplace() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing == nil {
		h.unplaceLocked()
	}
}

// failedLocked has the folder chosen still after a copy that did not come
// about. The project that was made for it stays the one it goes into, unless
// it has files.
func (h *Home) failedLocked(err error) {
	p := h.placing
	if p == nil {
		return
	}
	if p.seen == nil {
		h.unplaceLocked()
		return
	}
	if p.goes != "" {
		p.into, p.goes = p.goes, ""
	}
	if err != nil && h.o.HasFiles != nil && h.o.HasFiles(err) {
		p.into = ""
	}
	p.stage, p.fresh, p.waiting, p.why = placeLook, nil, false, ""
}

// during does something that the user can stop, beside the request.
func (h *Home) during(d homeDoing, do func(ctx context.Context) error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx, ok := h.beginLocked(d)
	if !ok {
		return false
	}
	mine := h.doing
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		err := do(ctx)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.doing != mine { // it led on to something else
			return
		}
		if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			h.problem = homeProblem(err)
		}
		h.endLocked()
		h.tellLocked()
	}()
	return true
}

// placeable is whether a project can be made for this account at all.
func (h *Home) placeable(w http.ResponseWriter) bool {
	if h.o.SignIn == nil || h.o.Repos == nil {
		refuse(w, http.StatusNotFound, "Gitbox is not set up to sign in to GitHub on this PC.", "Ask whoever installed Gitbox.")
		return false
	}
	return true
}

func notNow(w http.ResponseWriter) {
	refuse(w, http.StatusConflict, "The page has moved on since.", "Go on with what it shows now.")
}

// folder has the student choose a folder, and looks at it: "up" is the one
// above it, and "again" the same one.
func (h *Home) folder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Into  string `json:"into"`
		Up    bool   `json:"up"`
		Again bool   `json:"again"`
	}
	if !decode(w, r, &in) || !h.placeable(w) {
		return
	}
	if h.o.Pick == nil || h.o.LookIn == nil {
		refuse(w, http.StatusNotFound, "Gitbox cannot show a window for folders here.", "")
		return
	}
	h.mu.Lock()
	busy, p, path, into := h.doing != nil || h.over, h.placing, "", ""
	good := true
	if p != nil && p.stage == placeLook {
		into = p.into
	}
	switch {
	case in.Up || in.Again:
		if good = p != nil && p.stage == placeLook; good {
			if path = p.path; in.Up {
				path = p.above
			}
			good = path != ""
		}
	case in.Into != "":
		into = in.Into
		good = slices.Contains(h.repos.Repos, HomeRepo{Name: into, Empty: true})
	}
	h.mu.Unlock()
	switch {
	case busy:
		taken(w)
	case !good && in.Into != "":
		refuse(w, http.StatusConflict, "That project is not in the list of empty ones any more.", "Look again, and choose another one.")
	case !good:
		notNow(w)
	default:
		h.afterSignIn(w, func() bool { return h.lookIn(path, into) })
	}
}

// afterSignIn does it now, or once somebody is signed in.
func (h *Home) afterSignIn(w http.ResponseWriter, do func() bool) {
	if !h.needsSignIn(wanted{do: do, lists: true}) && !do() {
		taken(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (h *Home) lookIn(path, into string) bool {
	d := homeDoing{What: "look", Said: "Looking at the folder.", Stop: true}
	if path == "" {
		d = homeDoing{What: "pick", Said: "Choose your project\u2019s folder in the window.", Stop: true}
	}
	return h.during(d, func(ctx context.Context) error {
		if path == "" {
			var err error
			if path, err = h.o.Pick(ctx); err != nil || path == "" {
				return err
			}
			h.mu.Lock()
			if ctx.Err() == nil && h.doing != nil {
				h.doing.What, h.doing.Said = "look", "Looking at the folder."
				h.tellLocked()
			}
			h.mu.Unlock()
		}
		f, err := h.o.LookIn(ctx, path)
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		h.unplaceKeepLocked()
		if err != nil {
			return err
		}
		h.placing = &placing{stage: placeLook, seen: cleanFolder(*f), path: path, above: f.Above, base: f.Name, name: textsafe.Line(f.Name, 200), into: into}
		return nil
	})
}

// unplaceKeepLocked is unplaceLocked without an end for what is under way.
func (h *Home) unplaceKeepLocked() {
	if h.placing != nil && h.placing.stop != nil {
		h.placing.stop()
	}
	h.placing = nil
}

// make goes on from the look: into the empty project that is there, or to
// GitHub's page for a new one.
func (h *Home) make(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	h.mu.Lock()
	p := h.placing
	busy := h.doing != nil || h.over
	good := p != nil && p.stage == placeLook
	held := good && len(p.seen.Unsaved)+len(p.seen.Held) > 0
	into := ""
	if good {
		into = p.into
	}
	h.mu.Unlock()
	switch {
	case busy:
		taken(w)
	case !good:
		notNow(w)
	case held:
		refuse(w, http.StatusConflict, "Visual Studio or another program still has files of this folder open.", "Save everything and close Visual Studio. Then look again.")
	case into != "":
		h.afterSignIn(w, func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.placing == p && h.putLocked(p, into)
		})
	default:
		h.afterSignIn(w, func() bool { return h.propose(p) })
	}
}

// name is a new project without a folder.
func (h *Home) name(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) || !h.placeable(w) {
		return
	}
	name := auth.ProjectName(strings.TrimSpace(in.Name))
	if name == "" {
		refuse(w, http.StatusConflict, "GitHub needs a name with letters from A to Z, or digits.", "Type a name, such as StudentWeb.")
		return
	}
	h.afterSignIn(w, func() bool { return h.propose(&placing{base: name}) })
}

// propose asks what is on GitHub already, against which "new" is measured,
// and then leads to the page for a new project.
func (h *Home) propose(p *placing) bool {
	return h.during(homeDoing{What: "list", Said: "Asking GitHub for your projects.", Stop: true}, func(ctx context.Context) error {
		repos, err := h.read(ctx, true)
		for errors.Is(err, ErrNotAsked) {
			select {
			case <-ctx.Done():
				return nil
			case <-h.o.after(time.Second):
			}
			repos, err = h.read(ctx, true)
		}
		if err != nil {
			return err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		if h.placing != p {
			h.unplaceKeepLocked()
		}
		p.had = map[string]bool{}
		for _, r := range repos.Repos {
			p.had[strings.ToLower(r.Name)] = true
		}
		p.name = p.base
		for n := 2; p.had[strings.ToLower(h.account+"/"+p.name)]; n++ {
			p.name = fmt.Sprintf("%s-%d", p.base, n)
		}
		// The name has only letters that mean nothing in an address.
		p.page = linkTo("https://github.com/new?name=" + p.name + "&visibility=private")
		p.stage = placeMake
		h.placing = p
		return nil
	})
}

// made is that the student pressed GitHub's button.
func (h *Home) made(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	h.mu.Lock()
	p := h.placing
	good := p != nil && p.stage == placeMake
	h.mu.Unlock()
	if !good {
		notNow(w)
		return
	}
	if !h.during(homeDoing{What: "list", Said: "Asking GitHub for your projects.", Stop: true}, func(ctx context.Context) error {
		repos, err := h.read(ctx, false)
		if err != nil && !errors.Is(err, ErrNotAsked) {
			return err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() == nil && h.placing == p {
			h.stop()
			h.doing, h.stop = nil, nil
			if !h.foundLocked(p, repos) {
				h.watchLocked(p, false)
			}
			h.tellLocked()
		}
		return nil
	}) {
		taken(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

// foundLocked is whether the project for p is among repos, and goes on with
// it: one of the account's own, with the proposed name. An old one of that
// name can show up as well, once Gitbox is let in everywhere; so with others
// beside it, it has to be empty. Whatever else is new is for the student to
// tell.
func (h *Home) foundLocked(p *placing, repos HomeRepos) bool {
	p.fresh = nil
	for _, r := range repos.Repos {
		if !p.had[strings.ToLower(r.Name)] {
			p.fresh = append(p.fresh, r)
		}
	}
	for _, r := range p.fresh {
		if strings.EqualFold(r.Name, h.account+"/"+p.name) && (r.Empty || len(p.fresh) == 1) {
			return h.putLocked(p, r.Name)
		}
	}
	mine := strings.ToLower(h.account) + "/"
	rank := func(r HomeRepo) (n int) { // the likely ones first
		if !r.Empty {
			n += 2
		}
		if !strings.HasPrefix(strings.ToLower(r.Name), mine) {
			n++
		}
		return n
	}
	slices.SortStableFunc(p.fresh, func(a, b HomeRepo) int { return rank(a) - rank(b) })
	switch {
	case len(p.fresh) > 0:
		p.stage = placeWhich
	case repos.All:
		p.stage = placeWait
	default:
		p.stage = placeAllow
	}
	return false
}

// putLocked has p go into repo, or repo come here if there is no folder.
func (h *Home) putLocked(p *placing, repo string) bool {
	c, d := getting(repo)
	if p.seen != nil {
		c.Folder = p.path
		d.What, d.Said = "put", "Bringing "+d.Name+" and your folder together."
	}
	if !h.chooseLocked(c, d) {
		return false
	}
	if p.stop != nil {
		p.stop()
	}
	p.goes, p.waiting = repo, false
	return true
}

// watchLocked looks for the project of p by itself for a while, at once if
// now is set.
func (h *Home) watchLocked(p *placing, now bool) {
	if p.stop != nil {
		p.stop()
	}
	var ctx context.Context
	ctx, p.stop = context.WithCancel(h.ctx)
	p.waiting, p.why = true, ""
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		until := time.Now().Add(placeFor)
		for n := 0; n < int(placeFor/placeEvery) && time.Now().Before(until); n++ {
			if n > 0 || !now {
				select {
				case <-ctx.Done():
					return
				case <-h.o.after(placeEvery):
				}
			}
			repos, err := h.read(ctx, false)
			h.mu.Lock()
			if ctx.Err() != nil {
				h.mu.Unlock()
				return
			}
			p.why = ""
			switch {
			case errors.Is(err, ErrNotAsked):
			case err != nil:
				p.why = line(err.Error())
			case h.doing == nil && h.foundLocked(p, repos):
				h.mu.Unlock()
				return
			}
			h.tellLocked()
			h.mu.Unlock()
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() == nil {
			p.waiting = false
			h.tellLocked()
		}
	}()
}

// watchAgain is "Look again" while a project is waited for.
func (h *Home) watchAgain() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.placing
	if p == nil || h.doing != nil || p.stage == placeLook || p.stage == placeMake {
		return false
	}
	h.problem, h.told = nil, ""
	h.watchLocked(p, true)
	h.tellLocked()
	return true
}

// pick is the student's answer to which of the new projects it is.
func (h *Home) pick(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Repo string `json:"repo"`
	}
	if !decode(w, r, &in) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.placing
	switch {
	case h.doing != nil:
		taken(w)
	case p == nil || p.stage != placeWhich || !slices.ContainsFunc(p.fresh, func(r HomeRepo) bool { return r.Name == in.Repo }):
		notNow(w)
	case !h.putLocked(p, in.Repo):
		taken(w)
	default:
		writeJSON(w, http.StatusOK, map[string]any{})
	}
}

// leave gives up what is on its way. Nothing was changed anywhere so far.
func (h *Home) leave(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing != nil {
		taken(w)
		return
	}
	h.unplaceLocked()
	h.problem, h.told = nil, ""
	h.tellLocked()
	writeJSON(w, http.StatusOK, map[string]any{})
}

// visit opens the page of GitHub's that the stage is about in the browser of
// this PC.
func (h *Home) visit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		What string `json:"what"`
	}
	if !decode(w, r, &in) {
		return
	}
	h.mu.Lock()
	p := h.placing
	good := p != nil && h.doing == nil && (in.What == "new" && p.stage == placeMake || in.What == "allow" && p.stage == placeAllow && h.allow.Address != "")
	name := ""
	if good {
		name = p.name
	}
	h.mu.Unlock()
	switch {
	case !good:
		notNow(w)
	case h.o.Visit == nil:
		refuse(w, http.StatusNotFound, "Gitbox cannot open a browser here.", "Open the address by hand.")
	default:
		if err := h.o.Visit(in.What, name); err != nil {
			refuse(w, http.StatusConflict, "Gitbox could not open your browser.", "Open the address by hand.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	}
}

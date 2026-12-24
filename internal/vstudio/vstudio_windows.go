// Package vstudio asks the Visual Studio windows of the signed-in user
// what they hold unsaved (WINDOWS.md §10, S2 and S7). Each window makes
// its automation object known to other programs of the same user. A window
// that hangs can hold up whoever asks it, so Gitbox asks from a process of
// its own, `gitbox __vs`, that it can end.
//
// What a window says is only as good as the window: a busy one, or one
// that shows a dialog, does not answer. That is never "nothing unsaved".
package vstudio

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Program is Visual Studio's file name, in every version and edition.
const Program = "devenv.exe"

// MaxText is the most of one file's unsaved text that is read, in bytes.
const MaxText = 10 << 20

// MaxAnswer bounds what __vs writes.
const MaxAnswer = 256 << 20

// What a window is asked to do.
const (
	DoList = "list" // which files are unsaved
	DoRead = "read" // the same, with the text of those in the folder
	DoSave = "save" // save those in the folder, then the same as list
	// DoShow brings the window that has a solution of the folder open, or
	// that very solution, to the front.
	DoShow = "show"
)

// Kinds of files.
const (
	KindDocument = "document"
	KindProject  = "project"
	KindSolution = "solution"
)

// File is something that a window holds and has not saved.
type File struct {
	Path string `json:"path"` // as Visual Studio names it; only a name when it was never saved
	Kind string `json:"kind"`
	// Text is the file as it stands in the editor. Without one, or when
	// it could not be saved, Why says the reason.
	Text *string `json:"text,omitempty"`
	Why  string  `json:"why,omitempty"`
}

// Window is what one Visual Studio window says.
type Window struct {
	PID      uint32 `json:"pid"`
	Version  string `json:"version,omitempty"`  // "17.0" is 2022, "18.0" is 2026
	Solution string `json:"solution,omitempty"` // the open solution's file
	Unsaved  []File `json:"unsaved,omitempty"`
	Shown    bool   `json:"shown,omitempty"` // it has what DoShow asks for open
	// Trouble is why there is no usable answer; the rest says nothing
	// then.
	Trouble string `json:"trouble,omitempty"`
}

// Windows are the Visual Studio windows of this Windows session.
func Windows() ([]uint32, error) { return winsys.ProcessesHere(Program) }

// patience is how long a busy window is asked again.
const patience = 2500 * time.Millisecond

// TimeLimit is how long an answer to DoList or DoRead may take, and
// SaveTimeLimit one to DoSave: a window that asks its user something
// while it saves waits for them.
const (
	TimeLimit     = 8 * time.Second
	SaveTimeLimit = 20 * time.Second
)

const (
	maxFiles   = 1000 // unsaved files of a window, and projects of a solution
	maxDepth   = 16   // of solution folders
	maxName    = 1024
	namePrefix = "!VisualStudio.DTE."
	// saved is vsSaveStatus.vsSaveSucceeded.
	saved = 1

	kindFolder        = "{66A26720-8FB5-11D2-AA7E-00C04F688DDE}"
	kindMiscellaneous = "{66A2671D-8FB5-11D2-AA7E-00C04F688DDE}"
	kindUnloaded      = "{67294A52-A4F0-11D2-AA88-00C04F688DDE}"
)

// Ask puts the question to each window at the same time and calls tell
// with each answer, one at a time. It returns when all have answered,
// which a window that hangs may never do.
func Ask(do string, inside func(path string) bool, windows []uint32, tell func(Window)) {
	var all sync.WaitGroup
	var one sync.Mutex
	for _, pid := range windows {
		all.Add(1)
		go func() {
			defer all.Done()
			w := ask(do, inside, pid)
			one.Lock()
			defer one.Unlock()
			tell(w)
		}()
	}
	all.Wait()
}

func ask(do string, inside func(string) bool, pid uint32) Window {
	w := Window{PID: pid}
	leave, err := winsys.Automation()
	if err != nil {
		w.Trouble = err.Error()
		return w
	}
	defer leave()
	until := time.Now().Add(patience)
	for {
		w, err = askOnce(do, inside, pid, until)
		// A file that is closed while it is looked at is no reason to
		// give up, and neither is a window that is only just starting.
		if err == nil || time.Now().After(until) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		w = Window{PID: pid, Version: w.Version, Trouble: trouble(err, pid)}
	}
	return w
}

var errUnknown = errors.New("it does not answer other programs")

// trouble says in plain words why a window gave no usable answer.
func trouble(err error, pid uint32) string {
	switch {
	case winsys.OutOfReach(pid):
		return "it runs as administrator, which Gitbox does not"
	case busy(err):
		return "it is busy or shows a dialog"
	case errors.Is(err, errUnknown):
		return "it is starting or closing, or it asks you something"
	}
	return clean(err.Error(), 300)
}

func busy(err error) bool {
	return errors.Is(err, winsys.ResultCallRejected) || errors.Is(err, winsys.ResultRetryLater)
}

// patiently asks again while the window is busy.
func patiently[T any](until time.Time, f func() (T, error)) (T, error) {
	for {
		v, err := f()
		if err == nil || !busy(err) || time.Now().After(until) {
			return v, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// thing is an object of the window that is asked patiently.
type thing struct {
	o     *winsys.Object
	until time.Time
}

func (t thing) text(name string) (string, error) {
	return patiently(t.until, func() (string, error) { return t.o.Text(name) })
}
func (t thing) yes(name string) (bool, error) {
	return patiently(t.until, func() (bool, error) { return t.o.Bool(name) })
}
func (t thing) object(name string, args ...any) (thing, error) {
	o, err := patiently(t.until, func() (*winsys.Object, error) { return t.o.Object(name, args...) })
	return thing{o, t.until}, err
}
func (t thing) call(name string, args ...any) (any, error) {
	return patiently(t.until, func() (any, error) { return t.o.Call(name, args...) })
}
func (t thing) release() { t.o.Release() }

// each calls f with every member of a collection.
func (t thing) each(f func(thing) error) error {
	n, err := patiently(t.until, func() (int, error) { return t.o.Int("Count") })
	if err != nil {
		return err
	}
	for i := 1; i <= n && i <= maxFiles; i++ {
		m, err := t.object("Item", i)
		if err != nil {
			return err
		}
		if m.o == nil {
			continue
		}
		err = f(m)
		m.release()
		if err != nil {
			return err
		}
	}
	return nil
}

func askOnce(do string, inside func(string) bool, pid uint32, until time.Time) (Window, error) {
	w := Window{PID: pid}
	o, name, err := winsys.RunningObject(func(name string) bool {
		return strings.HasPrefix(name, namePrefix) && strings.HasSuffix(name, ":"+strconv.FormatUint(uint64(pid), 10))
	})
	if err != nil {
		return w, err
	}
	if o == nil {
		return w, errUnknown
	}
	dte := thing{o, until}
	defer dte.release()
	version, _, _ := strings.Cut(strings.TrimPrefix(name, namePrefix), ":")
	w.Version = clean(version, 20)
	if do == DoShow {
		return w, show(dte, inside, &w)
	}
	if do == DoSave {
		if err := save(dte, inside, &w); err != nil {
			return w, err
		}
	}
	refused := w.Unsaved // by name, why they were not saved
	w.Unsaved = nil
	err = look(dte, func(f File, t thing) error {
		if len(w.Unsaved) >= maxFiles {
			return fmt.Errorf("it has more than %d unsaved files", maxFiles)
		}
		if do == DoRead && inside(f.Path) {
			if f.Kind != KindDocument {
				f.Why = "Visual Studio shows changes to a " + f.Kind + " file only once it is saved"
			} else if text, err := read(t); busy(err) {
				return err
			} else if err != nil {
				f.Why = clean(err.Error(), 300)
			} else {
				f.Text = &text
			}
		}
		for _, r := range refused {
			if r.Path == f.Path && r.Kind == f.Kind {
				f.Why = r.Why
			}
		}
		w.Unsaved = append(w.Unsaved, f)
		return nil
	}, &w.Solution)
	return w, err
}

// show brings the window to the front if the solution that it has open is
// inside.
func show(dte thing, inside func(string) bool, w *Window) error {
	sln, err := dte.object("Solution")
	if err != nil || sln.o == nil {
		return err
	}
	defer sln.release()
	open, err := sln.yes("IsOpen")
	if err != nil || !open {
		return err
	}
	path, err := sln.text("FullName")
	if err != nil {
		return err
	}
	if w.Solution = clean(path, maxName); !inside(path) {
		return nil
	}
	w.Shown = true
	main, err := dte.object("MainWindow")
	if err != nil || main.o == nil {
		return err
	}
	defer main.release()
	window, err := patiently(dte.until, func() (int, error) { return main.o.Int("HWnd") })
	if err != nil {
		return err
	}
	winsys.ToFront(uintptr(window))
	return nil
}

// look calls f with everything that the window has not saved.
func look(dte thing, f func(File, thing) error, solution *string) error {
	docs, err := dte.object("Documents")
	if err != nil {
		return err
	}
	defer docs.release()
	seen := map[string]bool{} // a file open in two tabs is one document
	unsaved := func(t thing, kind string) error {
		ok, err := t.yes("Saved")
		if err != nil || ok {
			return err
		}
		path, err := t.text("FullName")
		if err != nil {
			return err
		}
		path = clean(path, maxName)
		if path == "" || seen[kind+path] {
			return nil
		}
		seen[kind+path] = true
		return f(File{Path: path, Kind: kind}, t)
	}
	if docs.o != nil {
		if err := docs.each(func(d thing) error { return unsaved(d, KindDocument) }); err != nil {
			return err
		}
	}
	sln, err := dte.object("Solution")
	if err != nil || sln.o == nil {
		return err
	}
	defer sln.release()
	open, err := sln.yes("IsOpen")
	if err != nil || !open {
		return err
	}
	path, err := sln.text("FullName")
	if err != nil {
		return err
	}
	if solution != nil {
		*solution = clean(path, maxName)
	}
	if err := unsaved(sln, KindSolution); err != nil {
		return err
	}
	projects, err := sln.object("Projects")
	if err != nil || projects.o == nil {
		return err
	}
	defer projects.release()
	return projects.each(func(p thing) error { return project(p, 0, unsaved) })
}

// project looks at a project, or at those in a solution folder.
func project(p thing, depth int, unsaved func(thing, string) error) error {
	kind, err := p.text("Kind")
	if err != nil {
		return err
	}
	switch strings.ToUpper(kind) {
	case kindMiscellaneous, kindUnloaded:
		return nil // no files of their own that could be unsaved
	case kindFolder:
		if depth >= maxDepth {
			return errors.New("its solution folders are nested too deeply")
		}
		items, err := p.object("ProjectItems")
		if err != nil || items.o == nil {
			return err
		}
		defer items.release()
		return items.each(func(i thing) error {
			sub, err := i.object("SubProject")
			if missing(err) || err == nil && sub.o == nil {
				return nil // a file in the folder
			} else if err != nil {
				return err
			}
			defer sub.release()
			return project(sub, depth+1, unsaved)
		})
	}
	err = unsaved(p, KindProject)
	if missing(err) {
		return nil // this kind of project has nothing to save
	}
	return err
}

func missing(err error) bool {
	return errors.Is(err, winsys.ResultNoMember) || errors.Is(err, winsys.ResultUnknownName) || errors.Is(err, winsys.ResultNotDone)
}

var errNoText = errors.New("it is open in a designer, which gives no text")

// read is a document's text as it stands in the editor.
func read(doc thing) (string, error) {
	t, err := doc.object("Object", "TextDocument")
	if busy(err) {
		return "", err
	}
	if err != nil || t.o == nil {
		return "", errNoText
	}
	defer t.release()
	start, err := t.object("StartPoint")
	if err != nil {
		return "", err
	}
	defer start.release()
	end, err := t.object("EndPoint")
	if err != nil {
		return "", err
	}
	defer end.release()
	if n, err := patiently(t.until, func() (int, error) { return end.o.Int("AbsoluteCharOffset") }); err != nil {
		return "", err
	} else if n > MaxText {
		return "", fmt.Errorf("it is larger than %d MiB", MaxText>>20)
	}
	point, err := t.object("CreateEditPoint", start.o)
	if err != nil {
		return "", err
	}
	if point.o == nil {
		return "", errNoText
	}
	defer point.release()
	a, err := point.call("GetText", end.o)
	if err != nil {
		return "", err
	}
	text, ok := a.(string)
	switch {
	case !ok && a != nil:
		return "", errNoText
	case len(text) > MaxText:
		return "", fmt.Errorf("it is larger than %d MiB", MaxText>>20)
	}
	return text, nil
}

// save saves what is unsaved in the folder, and lists in w what it did
// not save, with the reason. Only files that are there and may be written
// are saved: for others Visual Studio opens a dialog and waits. Saving a
// project saves the open files in it too, so once one of them was refused
// no project is saved.
func save(dte thing, inside func(string) bool, w *Window) error {
	return look(dte, func(f File, t thing) error {
		if !inside(f.Path) {
			return nil
		}
		if fi, err := os.Stat(f.Path); err != nil || !fi.Mode().IsRegular() {
			f.Why = "the file is no longer in the folder; save it in Visual Studio"
		} else if fi.Mode().Perm()&0o200 == 0 {
			f.Why = "the file is read-only; save it in Visual Studio"
		} else if f.Kind != KindDocument && len(w.Unsaved) > 0 {
			f.Why = "saving it would also save " + filepath.Base(w.Unsaved[0].Path)
		} else {
			switch f.Kind {
			case KindDocument:
				err = saveDocument(t, f.Path, w.Version)
			case KindProject:
				_, err = t.call("Save")
			case KindSolution:
				_, err = t.call("SaveAs", f.Path)
			}
			if busy(err) {
				return err
			}
			if err != nil {
				f.Why = clean(err.Error(), 300)
			}
		}
		if f.Why != "" {
			w.Unsaved = append(w.Unsaved, f)
		}
		return nil
	}, nil)
}

// saveDocument saves a document, unless Visual Studio would lose letters:
// told by another program, it writes question marks for what the file's
// old code page has not, without asking.
func saveDocument(doc thing, path, version string) error {
	text, err := read(doc)
	switch {
	case err == errNoText: // a designer, which writes the file its own way
	case err != nil:
		return err
	default:
		disk, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if _, fits := Encode(text, disk, version); !fits {
			return errors.New("it has letters that the file's old encoding cannot hold; press Ctrl+S in Visual Studio and answer Yes to save it as Unicode")
		}
	}
	a, err := doc.call("Save")
	if n, ok := a.(int); err == nil && ok && n != saved {
		err = errors.New("Visual Studio did not save it")
	}
	return err
}

// clean makes a short line of what another program says.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// Main is `gitbox __vs WHAT FOLDER PID...`: it writes each window's
// answer as a line of JSON as soon as it has it, so that those that
// answered count when Gitbox ends it because another one hangs.
func Main(args []string) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, "gitbox __vs: "+format+"\n", a...)
		return 125
	}
	if len(args) < 3 || !slices.Contains([]string{DoList, DoRead, DoSave, DoShow}, args[0]) {
		return fail("it takes list, read, save or show, a folder, and the windows")
	}
	if !filepath.IsAbs(args[1]) || filepath.Clean(args[1]) != args[1] {
		return fail("the folder must be a clean absolute path")
	}
	var windows []uint32
	for _, a := range args[2:] {
		n, err := strconv.ParseUint(a, 10, 32)
		if err != nil {
			return fail("%q is not a process", a)
		}
		windows = append(windows, uint32(n))
	}
	inside := Inside(args[1])
	if args[0] == DoShow {
		inside = func(path string) bool { return Same(args[1], path) || Inside(args[1])(path) }
	}
	code := 0
	Ask(args[0], inside, windows, func(w Window) {
		b, err := json.Marshal(w)
		if err == nil {
			_, err = os.Stdout.Write(append(b, '\n'))
		}
		if err != nil {
			code = fail("%v", err)
		}
	})
	return code
}

// Parse reads what Main wrote, of which the last line may be cut off.
func Parse(r io.Reader) []Window {
	var all []Window
	b := bufio.NewReader(r)
	for {
		line, err := b.ReadBytes('\n')
		if err != nil {
			return all
		}
		var w Window
		if json.Unmarshal(line, &w) == nil {
			all = append(all, w)
		}
	}
}

// Within is where path is in folder, with forward slashes, and whether it
// is in it at all, by whatever name Visual Studio reached the file.
func Within(folder, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false // a file that was never saved has only a name
	}
	if rel, ok := under(folder, filepath.Clean(path)); ok {
		return rel, true
	}
	to, err := winsys.FinalPath(folder)
	if err != nil {
		return "", false
	}
	from, err := winsys.FinalPath(path)
	if err != nil {
		return "", false
	}
	return under(to, from)
}

func under(folder, path string) (string, bool) {
	f := strings.TrimSuffix(folder, `\`) + `\`
	if len(path) <= len(f) || winsys.UpperName(path[:len(f)]) != winsys.UpperName(f) {
		return "", false
	}
	return filepath.ToSlash(path[len(f):]), true
}

// Same is whether both paths lead to the same file or folder.
func Same(a, b string) bool {
	if winsys.UpperName(filepath.Clean(a)) == winsys.UpperName(filepath.Clean(b)) {
		return true
	}
	x, err := winsys.FinalPath(a)
	if err != nil {
		return false
	}
	y, err := winsys.FinalPath(b)
	return err == nil && winsys.UpperName(x) == winsys.UpperName(y)
}

// Inside is Within for one folder.
func Inside(folder string) func(string) bool {
	return func(path string) bool { _, ok := Within(folder, path); return ok }
}

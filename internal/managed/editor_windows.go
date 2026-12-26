package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Editors is what the open Visual Studio windows say that they have not
// saved. It says "nothing unsaved" only when Silent is empty too.
type Editors struct {
	Unsaved []Unsaved // files of this project
	// Silent says of each window that gave no usable answer why not. It
	// may have this project open, or another one.
	Silent []string
}

// Unsaved is a file of the project with changes that Visual Studio has
// not saved.
type Unsaved struct {
	Path string // in the project, with forward slashes
	Kind string // vstudio's
	// Text is the file as the editor holds it, when that was asked for.
	// Why says why there is none, or why it could not be saved.
	Text *string
	Why  string
	// Version is Visual Studio's, on which the encoding of Text depends.
	Version string
}

// Editors asks every open Visual Studio window; do is one of vstudio's
// questions. With none open it asks nobody.
func (p *Project) Editors(self, do string) *Editors {
	return askEditors(self, do, p.Folder, p.dir, p.git)
}

// askEditors is Editors for any folder; dir is where the question runs.
func askEditors(self, do, folder, dir, git string) *Editors {
	windows, err := vstudio.Windows()
	if err != nil {
		return &Editors{Silent: []string{"Windows did not say which are open: " + err.Error()}}
	}
	if len(windows) == 0 {
		return &Editors{}
	}
	args := []string{"__vs", do, folder}
	for _, w := range windows {
		args = append(args, strconv.FormatUint(uint64(w), 10))
	}
	c := exec.Command(self, args...)
	c.Dir, c.Env = dir, winproc.Env(baseEnv(git))
	out := &capped{n: vstudio.MaxAnswer}
	c.Stdout = out
	limit := vstudio.TimeLimit
	if do == vstudio.DoSave {
		limit = vstudio.SaveTimeLimit
	}
	err = winproc.Run(context.Background(), c, limit)
	late := "it did not answer in time"
	if do == vstudio.DoSave {
		late = "it did not finish saving; it may be asking you something"
	}
	if err != nil && !errors.Is(err, winproc.ErrTimeLimit) {
		late = err.Error()
	}
	return editorsOf(folder, windows, vstudio.Parse(&out.Buffer), late)
}

// EditorsAlone asks without starting another program, while Windows
// shuts down. A window that hangs is left behind.
func (p *Project) EditorsAlone(limit time.Duration) *Editors {
	windows, err := vstudio.Windows()
	if err != nil || len(windows) == 0 {
		return &Editors{}
	}
	answers := make(chan vstudio.Window, len(windows))
	go vstudio.Ask(vstudio.DoRead, vstudio.Inside(p.Folder), windows, func(w vstudio.Window) { answers <- w })
	var got []vstudio.Window
	end := time.After(limit)
	for range windows {
		select {
		case w := <-answers:
			got = append(got, w)
			continue
		case <-end:
		}
		break
	}
	return editorsOf(p.Folder, windows, got, "it did not answer in time")
}

// names are the files that a copy of the folder would not have as Visual
// Studio shows them. A window that gave no usable answer may hold any.
func (e *Editors) names() []string {
	var out []string
	for _, u := range e.Unsaved {
		out = append(out, u.Path)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(e.Silent) > 0 {
		out = append(out, "a Visual Studio window that does not answer")
	}
	return out
}

// editorsOf makes sense of the answers to one question about a folder;
// late is why a window is not among them.
func editorsOf(folder string, asked []uint32, answers []vstudio.Window, late string) *Editors {
	e := &Editors{}
	open, err := vstudio.Windows()
	gone := func(pid uint32) bool { return err == nil && !slices.Contains(open, pid) }
	silent := func(why string) {
		if !slices.Contains(e.Silent, why) {
			e.Silent = append(e.Silent, why)
		}
	}
	at := map[string]int{}
	for _, pid := range asked {
		i := slices.IndexFunc(answers, func(w vstudio.Window) bool { return w.PID == pid })
		switch {
		case (i < 0 || answers[i].Trouble != "") && gone(pid):
			continue // closed meanwhile, and what it held with it
		case i < 0:
			silent(late)
			continue
		case answers[i].Trouble != "":
			silent(answers[i].Trouble)
			continue
		}
		for _, f := range answers[i].Unsaved {
			rel, in := vstudio.Within(folder, f.Path)
			if !in {
				continue
			}
			u := Unsaved{Path: rel, Kind: f.Kind, Text: f.Text, Why: f.Why, Version: answers[i].Version}
			key := f.Kind + "\x00" + winsys.UpperName(rel)
			if j, twice := at[key]; twice {
				if a, b := e.Unsaved[j].Text, u.Text; a != nil && b != nil && *a != *b {
					e.Unsaved[j].Why = "two Visual Studio windows hold different versions of it, and this is one of them"
				}
				continue
			}
			at[key] = len(e.Unsaved)
			e.Unsaved = append(e.Unsaved, u)
		}
	}
	return e
}

// typed adds the text that Visual Studio has not saved to a listing of
// the project's files, for recovery.Capture, and says what is missing. A
// file that Git ignores is not in the listing and stays out.
func (p *Project) typed(e *Editors, l *recovery.Listing) (map[string][]byte, string) {
	var missing []string
	if len(e.Silent) > 0 {
		missing = append(missing, "Visual Studio gave no usable answer ("+strings.Join(e.Silent, "; ")+")")
	}
	if len(e.Unsaved) == 0 {
		return nil, strings.Join(missing, "; ")
	}
	listed := make(map[string]string, len(l.Files))
	for _, f := range l.Files {
		listed[winsys.UpperName(f)] = f
	}
	texts := map[string][]byte{}
	for _, u := range e.Unsaved {
		disk, err := readProjectFile(p.Folder, u.Path)
		name, known := listed[winsys.UpperName(u.Path)]
		if !known {
			if !errors.Is(err, os.ErrNotExist) {
				continue // Git ignores it
			}
			name = u.Path
		}
		if u.Why != "" {
			missing = append(missing, u.Path+": "+u.Why)
		}
		if u.Text == nil {
			continue
		}
		if err != nil {
			disk = nil
		}
		b, _ := vstudio.Encode(*u.Text, disk, u.Version)
		if err == nil && string(b) == string(disk) {
			continue // typed and taken back
		}
		if !known {
			l.Files = append(l.Files, name)
			listed[winsys.UpperName(name)] = name
		}
		texts[name] = b
	}
	return texts, strings.Join(missing, "; ")
}

// readProjectFile reads a file of the project, through no link.
func readProjectFile(folder, rel string) ([]byte, error) {
	local := filepath.FromSlash(rel)
	if link, err := fsafe.LinkOnTheWay(folder, local); err != nil {
		return nil, err
	} else if link {
		return nil, errors.New("it is behind a link")
	}
	f, err := os.Open(filepath.Join(folder, local))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, recovery.DefaultMaxFileBytes+1))
	if err == nil && len(b) > recovery.DefaultMaxFileBytes {
		err = fmt.Errorf("it is larger than %d MiB", recovery.DefaultMaxFileBytes>>20)
	}
	return b, err
}

// note shortens what a copy says about missing typing to what a manifest
// holds, on one line.
func note(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	for len(s) > recovery.MaxNote-3 {
		r := []rune(s)
		s = string(r[:len(r)-max(1, (len(s)-recovery.MaxNote+3)/4)])
		if len(s) <= recovery.MaxNote-3 {
			return s + "…"
		}
	}
	return s
}

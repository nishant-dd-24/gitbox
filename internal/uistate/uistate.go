// Package uistate keeps what the user interfaces remember between runs:
// which screens have "More options" open (D-048, D-061), and for each GitHub
// account how the page looks to its owner (D-087). It is
// presentation only. Nothing that enforces security reads it, and a
// missing or damaged file only means the interfaces start from their
// defaults.
package uistate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// FileName is the file's name in Gitbox's state directory
// (workspace.Manager.StateDir, never mounted into a sandbox).
const FileName = "ui.json"

const maxSize = 64 << 10

var screenName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// State is what is remembered.
type State struct {
	// More holds the screens whose "More options" are open.
	More map[string]bool `json:"more_options,omitempty"`
	// People has the choices of each person by the number of their GitHub
	// account: on a shared PC everybody has the same Windows account. Nobody
	// is Here, where only one person uses the PC.
	People map[string]*Prefs `json:"people,omitempty"`
}

// Here is the person who uses a PC of their own.
const Here = "here"

// Prefs are one person's choices. They hold no name.
type Prefs struct {
	Level string   `json:"level,omitempty"` // "" is not chosen
	Theme string   `json:"theme,omitempty"` // "" follows the system
	Hints []string `json:"hints,omitempty"` // those that did their work
}

// So many fit into a file of maxSize.
const maxPeople, maxHints = 200, 20

var person = regexp.MustCompile(`^([1-9][0-9]{0,18}|here)$`)

func (p *Prefs) valid() bool {
	return p != nil && (p.Level == "" || slices.Contains([]string{"beginner", "advanced", "expert"}, p.Level)) &&
		(p.Theme == "" || p.Theme == "light" || p.Theme == "dark") &&
		len(p.Hints) <= maxHints && !slices.ContainsFunc(p.Hints, func(h string) bool { return !screenName.MatchString(h) })
}

// Of are the choices of who; false is somebody new.
func (s *State) Of(who string) (Prefs, bool) {
	if s == nil || s.People[who] == nil {
		return Prefs{}, false
	}
	p := *s.People[who]
	p.Hints = slices.Clone(p.Hints)
	return p, true
}

// Set keeps the choices of who.
func (s *State) Set(who string, p Prefs) error {
	if !person.MatchString(who) || !p.valid() {
		return fmt.Errorf("ui state: these are no choices that can be kept")
	}
	if s.People == nil {
		s.People = map[string]*Prefs{}
	}
	if s.People[who] == nil && len(s.People) >= maxPeople {
		clear(s.People) // a lab after years: everybody chooses once more
	}
	p.Hints = slices.Clone(p.Hints)
	s.People[who] = &p
	return nil
}

// MoreOpen reports whether screen has "More options" open.
func (s *State) MoreOpen(screen string) bool { return s != nil && s.More[screen] }

// SetMore opens or closes "More options" on screen.
func (s *State) SetMore(screen string, open bool) error {
	if !screenName.MatchString(screen) {
		return fmt.Errorf("ui state: bad screen name %q", screen)
	}
	if s.More == nil {
		s.More = map[string]bool{}
	}
	if open {
		s.More[screen] = true
	} else {
		delete(s.More, screen)
	}
	return nil
}

// Load reads the state from dir. A missing file is the empty state. A
// file that cannot be used is reported with the empty state, so the
// caller can log it and carry on.
func Load(dir string) (*State, error) {
	empty := &State{}
	f, err := fsafe.OpenFile(filepath.Join(dir, FileName), os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("ui state: %w", err)
	}
	defer f.Close()
	fi, err := fsafe.Fstat(f)
	if err != nil {
		return empty, fmt.Errorf("ui state: %w", err)
	}
	if !fi.Mine || fi.Others&fsafe.Write != 0 || !fi.Mode().IsRegular() {
		return empty, fmt.Errorf("ui state: %s is not a private file of yours; ignored", f.Name())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return empty, fmt.Errorf("ui state: %w", err)
	}
	if len(data) > maxSize {
		return empty, fmt.Errorf("ui state: %s is too large; ignored", f.Name())
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return empty, fmt.Errorf("ui state: %s: %w; ignored", f.Name(), err)
	}
	for k := range s.More {
		if !screenName.MatchString(k) {
			delete(s.More, k)
		}
	}
	for k, p := range s.People {
		if !person.MatchString(k) || !p.valid() {
			delete(s.People, k)
		}
	}
	return &s, nil
}

// Save writes the state to dir, 0600, replacing the file in one rename.
func Save(dir string, s *State) error {
	if err := fsafe.MkdirAll(dir); err != nil {
		return fmt.Errorf("ui state: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".ui-*.json")
	if err != nil {
		return fmt.Errorf("ui state: %w", err)
	}
	tmp := f.Name()
	_, werr := f.Write(append(data, '\n'))
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = fsafe.Replace(tmp, filepath.Join(dir, FileName))
	}
	if werr != nil {
		os.Remove(tmp)
		return fmt.Errorf("ui state: %w", werr)
	}
	return nil
}

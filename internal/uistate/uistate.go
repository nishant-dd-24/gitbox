// Package uistate keeps what the user interfaces remember between runs:
// which screens have "More options" open (D-048, D-061). It is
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
	"syscall"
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
	f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("ui state: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return empty, fmt.Errorf("ui state: %w", err)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o022 != 0 || !fi.Mode().IsRegular() {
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
	return &s, nil
}

// Save writes the state to dir, 0600, replacing the file in one rename.
func Save(dir string, s *State) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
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
		werr = os.Rename(tmp, filepath.Join(dir, FileName))
	}
	if werr != nil {
		os.Remove(tmp)
		return fmt.Errorf("ui state: %w", werr)
	}
	return nil
}

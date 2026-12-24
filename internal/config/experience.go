package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// Experience levels (addendum §2; D-024, D-048). The level decides what
// the interfaces show and how they explain it. Nothing that enforces
// security reads it.
const (
	Beginner = "beginner"
	Advanced = "advanced"
	Expert   = "expert"
)

// Levels lists the experience levels, least to most shown.
var Levels = []string{Beginner, Advanced, Expert}

// UI is the `ui` section (addendum §11; D-025, D-060).
type UI struct {
	// Experience is "" until it is chosen, then one of Levels.
	Experience string `json:"experience"`
	// Interface is the interface `gitbox` opens: auto, tui, web or cli.
	Interface string `json:"interface"`
	// Explanations shows plain-language explanations (addendum §9).
	Explanations bool `json:"explanations"`
}

// Level is the experience level in force: the chosen one, or beginner
// while none is chosen (addendum §2.1).
func (u UI) Level() string {
	if u.Experience == "" {
		return Beginner
	}
	return u.Experience
}

// Git is the `git` section. Each key here describes a guarantee Gitbox
// keeps whatever the configuration says, so the only value accepted is
// the one that matches what Gitbox does (D-060). They are accepted at
// all so that a configuration written from the addendum's example gets a
// plain answer instead of "unknown field".
type Git struct {
	// AutomaticCheckpoints: Gitbox makes a checkpoint (commit) only
	// when asked; the automatic copies are recovery snapshots.
	AutomaticCheckpoints *bool `json:"automatic_checkpoints,omitempty"`
	// RecoverySnapshots: a recovery snapshot comes before every Git
	// change (addendum §10.1), so it cannot be turned off alone.
	RecoverySnapshots *bool `json:"recovery_snapshots,omitempty"`
	// AutomaticRecoveryBranch: a recovery branch is made only by
	// `gitbox recover upload`, after review (D-052).
	AutomaticRecoveryBranch *bool `json:"automatic_recovery_branch,omitempty"`
	// AutomaticMerge: nothing is ever combined without a yes
	// (addendum §6.6, D-056).
	AutomaticMerge *bool `json:"automatic_merge,omitempty"`
}

// Recovery is the `recovery` section (addendum §6; D-045, D-046).
type Recovery struct {
	// Enabled keeps recovery snapshots. Turned off, a session keeps no
	// copies and Git changes are refused, because each needs a
	// snapshot first.
	Enabled bool `json:"enabled"`
	// SnapshotInterval is how often the workspace is copied while a
	// session runs, as a Go duration ("5m", "90s").
	SnapshotInterval string `json:"snapshot_interval"`
	// PreserveUncommittedChanges: a snapshot always holds the files as
	// they are, saved in a checkpoint or not. Fixed, as in Git.
	PreserveUncommittedChanges *bool `json:"preserve_uncommitted_changes,omitempty"`
	// AutomaticRemoteUpload: nothing leaves the computer without a
	// review and a yes (D-052). Fixed, as in Git; but in Managed Mode on
	// Windows it is the backup to GitHub, on unless false (D-086 r).
	AutomaticRemoteUpload *bool `json:"automatic_remote_upload,omitempty"`
}

// Snapshot interval bounds. Below the minimum the copies would crowd
// the disk and the session; above the maximum they stop being useful.
const (
	MinSnapshotInterval     = 30 * time.Second
	MaxSnapshotInterval     = 24 * time.Hour
	DefaultSnapshotInterval = 5 * time.Minute
)

// Interval is the snapshot interval in force. The value has passed
// Validate, so it parses.
func (r Recovery) Interval() time.Duration {
	if r.SnapshotInterval == "" {
		return DefaultSnapshotInterval
	}
	d, err := time.ParseDuration(r.SnapshotInterval)
	if err != nil {
		return DefaultSnapshotInterval
	}
	return d
}

// managed is whether this Gitbox has Managed Mode, which is on Windows.
const managed = runtime.GOOS == "windows"

// BacksUp is whether Managed Mode backs the work up to GitHub.
func (r Recovery) BacksUp() bool {
	return managed && (r.AutomaticRemoteUpload == nil || *r.AutomaticRemoteUpload)
}

func defaultUI() UI { return UI{Interface: "auto", Explanations: true} }

func defaultRecovery() Recovery {
	return Recovery{Enabled: true, SnapshotInterval: DefaultSnapshotInterval.String()}
}

// ValidLevel reports whether s names an experience level.
func ValidLevel(s string) bool {
	for _, l := range Levels {
		if s == l {
			return true
		}
	}
	return false
}

func (c *Config) validateExperience(add func(string, ...any)) {
	if e := c.UI.Experience; e != "" && !ValidLevel(e) {
		add("ui.experience %q: want beginner, advanced or expert", e)
	}
	switch c.UI.Interface {
	case "auto", "tui", "web", "cli":
	default:
		add("ui.interface %q: want auto, tui, web or cli", c.UI.Interface)
	}
	fixed := func(key string, v *bool, want bool, why string) {
		if v != nil && *v != want {
			add("%s cannot be %v: %s", key, *v, why)
		}
	}
	g := c.Git
	fixed("git.automatic_checkpoints", g.AutomaticCheckpoints, false,
		"Gitbox makes a checkpoint only when you ask; the automatic copies are recovery snapshots (recovery.enabled)")
	fixed("git.recovery_snapshots", g.RecoverySnapshots, true,
		"a recovery snapshot comes before every Git change; to keep no snapshots at all, set recovery.enabled to false, and Git changes will be refused")
	fixed("git.automatic_recovery_branch", g.AutomaticRecoveryBranch, false,
		"a recovery branch is made only by 'gitbox recover upload', after you review it")
	fixed("git.automatic_merge", g.AutomaticMerge, false,
		"nothing is combined without your yes")
	r := c.Recovery
	fixed("recovery.preserve_uncommitted_changes", r.PreserveUncommittedChanges, true,
		"a recovery snapshot always holds your files as they are, saved in a checkpoint or not")
	if !managed {
		fixed("recovery.automatic_remote_upload", r.AutomaticRemoteUpload, false,
			"nothing leaves this computer without your review and yes ('gitbox recover upload')")
	}
	if s := r.SnapshotInterval; s != "" {
		d, err := time.ParseDuration(s)
		switch {
		case err != nil:
			add("recovery.snapshot_interval %q: want a duration such as 5m or 90s", s)
		case d < MinSnapshotInterval || d > MaxSnapshotInterval:
			add("recovery.snapshot_interval %q out of range %v..%v", s, MinSnapshotInterval, MaxSnapshotInterval)
		}
	}
}

// String names a level for messages: "beginner (not chosen yet)" when
// none is chosen.
func (u UI) String() string {
	if u.Experience == "" {
		return fmt.Sprintf("%s (not chosen yet)", Beginner)
	}
	return u.Experience
}

// SetExperience chooses the experience level in the configuration file
// at path (PLAN 14.1). The file is checked as Load checks it, only
// ui.experience changes (other keys keep their values; JSON keeps no
// comments or order to lose beyond key order), the result must load,
// and it replaces the file in one rename, so a crash leaves the old file
// or the new one. A missing file is created, 0600, in a 0700 directory.
func SetExperience(path, level string) error {
	if !ValidLevel(level) {
		return fmt.Errorf("experience level %q: want beginner, advanced or expert", level)
	}
	doc := map[string]json.RawMessage{}
	mode := os.FileMode(0o600)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := fsafe.MkdirAll(filepath.Dir(path)); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	case err != nil:
		return fmt.Errorf("config: %w", err)
	default:
		if err := checkFileSafety(path); err != nil {
			return err
		}
		if _, err := parse(data, path); err != nil {
			return fmt.Errorf("%w (fix it before changing the level)", err)
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("config %s: %w", path, err)
		}
		if fi, err := os.Stat(path); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	ui := map[string]json.RawMessage{}
	if raw, ok := doc["ui"]; ok {
		if err := json.Unmarshal(raw, &ui); err != nil {
			return fmt.Errorf("config %s: ui: %w", path, err)
		}
	}
	ui["experience"], _ = json.Marshal(level)
	if doc["ui"], err = json.Marshal(ui); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if _, err := parse(out, path); err != nil {
		return err
	}
	return replaceFile(path, out, mode)
}

// replaceFile writes data next to path and renames it over path.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := fsafe.Replace(tmp, path); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

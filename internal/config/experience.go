package config

import (
	"fmt"
	"time"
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
	// review and a yes (D-052). Fixed, as in Git.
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
	fixed("recovery.automatic_remote_upload", r.AutomaticRemoteUpload, false,
		"nothing leaves this computer without your review and yes ('gitbox recover upload')")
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

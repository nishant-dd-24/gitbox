package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe/fsafetest"
)

func TestExperienceDefaults(t *testing.T) {
	c := Default()
	if c.UI.Experience != "" || c.UI.Level() != Beginner || c.UI.Interface != "auto" || !c.UI.Explanations {
		t.Fatalf("ui defaults: %+v", c.UI)
	}
	if !c.Recovery.Enabled || c.Recovery.Interval() != DefaultSnapshotInterval {
		t.Fatalf("recovery defaults: %+v", c.Recovery)
	}
	if c.UI.String() != "beginner (not chosen yet)" {
		t.Fatalf("String: %q", c.UI.String())
	}
}

// The addendum's example (§11), in JSON, loads as written except where
// it asks for something Gitbox does not do.
func TestAddendumExample(t *testing.T) {
	p := write(t, `{"ui":{"experience":"advanced","interface":"tui","explanations":false},
	"git":{"recovery_snapshots":true,"automatic_recovery_branch":false,"automatic_merge":false},
	"recovery":{"enabled":true,"snapshot_interval":"60s","preserve_uncommitted_changes":true,"automatic_remote_upload":false}}`, 0o600)
	c, err := Load(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.UI.Level() != Advanced || c.UI.Interface != "tui" || c.UI.Explanations {
		t.Fatalf("ui: %+v", c.UI)
	}
	if c.Recovery.Interval() != time.Minute {
		t.Fatalf("interval %v", c.Recovery.Interval())
	}
	// Leaving a section's keys out keeps the defaults of the others.
	p = write(t, `{"ui":{"experience":"expert"},"recovery":{"enabled":false}}`, 0o600)
	if c, err = Load(p, true); err != nil {
		t.Fatal(err)
	}
	if c.UI.Interface != "auto" || !c.UI.Explanations || c.Recovery.Enabled || c.Recovery.Interval() != DefaultSnapshotInterval {
		t.Fatalf("partial: %+v %+v", c.UI, c.Recovery)
	}
}

func TestExperienceRejects(t *testing.T) {
	cases := map[string][2]string{
		"level":         {`{"ui":{"experience":"guru"}}`, "ui.experience"},
		"interface":     {`{"ui":{"interface":"gtk"}}`, "ui.interface"},
		"checkpoints":   {`{"git":{"automatic_checkpoints":true}}`, "only when you ask"},
		"snapshots off": {`{"git":{"recovery_snapshots":false}}`, "recovery.enabled"},
		"branch":        {`{"git":{"automatic_recovery_branch":true}}`, "recover upload"},
		"merge":         {`{"git":{"automatic_merge":true}}`, "your yes"},
		"uncommitted":   {`{"recovery":{"preserve_uncommitted_changes":false}}`, "as they are"},
		"interval":      {`{"recovery":{"snapshot_interval":"often"}}`, "duration"},
		"short":         {`{"recovery":{"snapshot_interval":"5s"}}`, "out of range"},
		"long":          {`{"recovery":{"snapshot_interval":"48h"}}`, "out of range"},
		"unknown":       {`{"ui":{"theme":"dark"}}`, "unknown field"},
	}
	for name, c := range cases {
		p := write(t, c[0], 0o600)
		_, err := Load(p, true)
		if err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c[1])
		}
	}
}

// On Linux nothing is uploaded without a yes, whatever the file says. In
// Managed Mode, on Windows, it is the backup, which can be turned off.
func TestAutomaticUpload(t *testing.T) {
	windows := runtime.GOOS == "windows"
	for body, on := range map[string]bool{`{}`: windows, `{"recovery":{"automatic_remote_upload":false}}`: false} {
		c, err := Load(write(t, body, 0o600), true)
		if err != nil || c.Recovery.BacksUp() != on {
			t.Errorf("%s: %v %v, want %v", body, c, err, on)
		}
	}
	c, err := Load(write(t, `{"recovery":{"automatic_remote_upload":true}}`, 0o600), true)
	if windows && (err != nil || !c.Recovery.BacksUp()) {
		t.Errorf("turned on: %+v %v", c, err)
	}
	if !windows && (err == nil || !strings.Contains(err.Error(), "review and yes")) {
		t.Errorf("turned on: %v", err)
	}
}

func TestIdleSignOut(t *testing.T) {
	windows := runtime.GOOS == "windows"
	for body, want := range map[string]time.Duration{`{}`: DefaultIdleSignOut, `{"auth":{"idle_sign_out":"5m"}}`: 5 * time.Minute,
		`{"auth":{"idle_sign_out":"0s"}}`: 0, `{"auth":{"idle_sign_out":"24h"}}`: 0, `{"auth":{"idle_sign_out":"never"}}`: 0} {
		if body != `{}` && !windows {
			want = 0
		}
		c, err := Load(write(t, body, 0o600), true)
		switch {
		case want == 0 && (err == nil || !strings.Contains(err.Error(), "auth.idle_sign_out")):
			t.Errorf("%s is accepted: %v", body, err)
		case want != 0 && (err != nil || c.Auth.Idle() != want):
			t.Errorf("%s: %v, want %v", body, err, want)
		}
	}
}

func TestSetExperience(t *testing.T) {
	// A missing file is created, private, in a private directory.
	p := filepath.Join(t.TempDir(), "gitbox", "config.json")
	if err := SetExperience(p, Advanced); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p, true)
	if err != nil || c.UI.Experience != Advanced {
		t.Fatalf("%+v %v", c, err)
	}
	fsafetest.CheckPrivate(t, p)
	fsafetest.CheckPrivate(t, filepath.Dir(p))

	// Other keys keep their values; the mode is kept.
	p = write(t, `{"profile":"standard","network":{"allow":["proxy.golang.org"]},"ui":{"interface":"tui","experience":"beginner"}}`, 0o640)
	if err := SetExperience(p, Expert); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(p, true); err != nil {
		t.Fatal(err)
	}
	if c.UI.Experience != Expert || c.UI.Interface != "tui" || c.Profile != "standard" || len(c.Network.Allow) != 1 {
		t.Fatalf("%+v", c)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 && runtime.GOOS != "windows" {
		t.Fatalf("mode %o", fi.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".config-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}

	// A file Load refuses is left as it is.
	for name, c := range map[string]struct {
		body string
		mode os.FileMode
	}{
		"invalid":  {`{"profile":"loose"}`, 0o600},
		"writable": {`{}`, 0o666},
		"broken":   {`{"ui":`, 0o600},
	} {
		p := write(t, c.body, c.mode)
		if err := SetExperience(p, Expert); err == nil {
			t.Errorf("%s: changed", name)
		}
		if b, _ := os.ReadFile(p); string(b) != c.body {
			t.Errorf("%s: file now %q", name, b)
		}
	}
	if err := SetExperience(filepath.Join(t.TempDir(), "c.json"), "guru"); err == nil {
		t.Fatal("unknown level accepted")
	}
}

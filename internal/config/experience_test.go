package config

import (
	"strings"
	"testing"
	"time"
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
		"upload":        {`{"recovery":{"automatic_remote_upload":true}}`, "review and yes"},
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

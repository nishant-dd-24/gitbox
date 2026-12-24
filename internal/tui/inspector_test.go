package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nishant-dd-24/gitbox/internal/config"
)

func contract() *Contract {
	return &Contract{
		Backend: "bwrap", Profile: "strict", Checked: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC),
		Rows: []ContractRow{
			{What: "no network", Enforced: true},
			{What: "memory limit", Enforced: false},
		},
		Limits: []string{"Each operation may run for 5 minutes."},
	}
}

func teardown(ok bool) Teardown {
	t := Teardown{What: "status", Ended: time.Date(2026, 12, 16, 9, 1, 0, 0, time.UTC), Destroyed: ok,
		Steps: []TeardownStep{
			{Name: "terminate sandbox", State: "done", Tries: 1},
			{Name: "remove cgroup", State: "SKIPPED", Err: "no cgroup on this host"},
			{Name: "release workspace lock", State: "done", Tries: 1},
		}}
	if !ok {
		t.Steps[0] = TeardownStep{Name: "terminate sandbox", State: "FAILED", Tries: 3, Err: "still running"}
	}
	return t
}

func TestInspectorBeginnerSummary(t *testing.T) {
	l := &Ledger{}
	l.Add(teardown(true)) // before the screen starts: kept until it does
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Beginner,
		Contract: contract(), Ledger: l, Sandbox: "bwrap, strict"}, 120, 40)
	for _, td := range l.attach(nil) {
		hn.send(teardownMsg{td})
	}
	hn.press("3")
	hn.has("Each Git operation runs in its own sandbox (bwrap, strict profile)",
		"Not enforced on this host: memory limit.",
		"was taken apart and each step", "checked: 2 done, 1 skipped.",
		"t technical details")
	hn.lacks("How the last sandbox was taken apart", "Protections")
	hn.press("t")
	hn.has("Protections", "NOT ENFORCED", "memory limit", "enforced", "no network",
		"Each operation may run for 5 minutes.", "reach GitHub only through Gitbox's broker",
		"How the last sandbox was taken apart", "SKIPPED", "remove cgroup: no cgroup on this host",
		"Sandboxes taken apart this session: 1", "t fewer details")
	hn.press("t")
	hn.lacks("Protections")
}

func TestInspectorAdvancedAndBroken(t *testing.T) {
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Advanced,
		Contract: contract()}, 120, 40)
	hn.press("3")
	hn.has("Protections", "No sandbox has ended yet in this session.")
	hn.lacks("t technical details")
	hn.send(teardownMsg{teardown(false)})
	hn.has("The sandbox for status was NOT fully taken apart.",
		"was NOT fully taken apart: 1 done, 1", "skipped, 1 failed.", "gitbox --cleanup removes what is left",
		"FAILED", "terminate sandbox (3 tries): still running")
	hn.send(teardownMsg{teardown(true)})
	hn.has("1 earlier sandbox of this session was NOT fully taken apart.", "Sandboxes taken apart this session: 2")
}

func TestInspectorDiagnose(t *testing.T) {
	calls := 0
	var fail error
	diag := func() ([]string, error) {
		calls++
		return []string{"bwrap: ok", "user namespaces: on"}, fail
	}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Expert,
		Diagnose: diag}, 120, 40)
	hn.press("3")
	hn.has("c check the host again")
	hn.press("c")
	if calls != 1 {
		t.Fatalf("the host check ran %d times", calls)
	}
	hn.has("Host check", "bwrap: ok", "user namespaces: on")
	fail = errors.New("no bwrap")
	hn.press("c")
	hn.has("The host check could not run: no bwrap")
}

func TestInspectorBehindTheGate(t *testing.T) {
	calls := 0
	hn := newHarness(t, Options{Blocked: []string{"bwrap: user namespaces are off"},
		Diagnose: func() ([]string, error) { calls++; return []string{"user namespaces: off"}, nil }}, 120, 40)
	hn.press("3")
	hn.has("No sandbox can start here", "none: the host check failed", "c check the host again")
	hn.lacks("t technical details")
	hn.press("c")
	hn.has("user namespaces: off")
	if calls != 1 {
		t.Fatalf("the host check ran %d times", calls)
	}
}

func TestLedgerIsSafeText(t *testing.T) {
	l := &Ledger{}
	l.Add(Teardown{What: "st\x1b]0;x\x07atus", Steps: []TeardownStep{{Name: "a\x1bb", State: "done", Err: "e\x07"}}})
	p := l.attach(nil)
	if len(p) != 1 {
		t.Fatalf("pending %d", len(p))
	}
	for _, s := range []string{p[0].What, p[0].Steps[0].Name, p[0].Steps[0].Err} {
		for _, r := range s {
			if r < 0x20 || r == 0x7f {
				t.Errorf("control character kept in %q", s)
			}
		}
	}
	var got []Teardown
	l.attach(func(m tea.Msg) { got = append(got, m.(teardownMsg).t) })
	l.Add(Teardown{What: "status"})
	if len(got) != 1 || got[0].What != "status" {
		t.Errorf("after attach, Add did not send: %v", got)
	}
}

// TestTrustedModeShown: a Trusted session says so on every screen, and
// the Inspector gives the three statements of the addendum's §6 in place
// of "each operation runs in its own sandbox".
func TestTrustedModeShown(t *testing.T) {
	tr := &Trusted{Path: "/home/ada/src/proj", Facts: []string{"First fact.", "Second fact.", "Third fact."}}
	hn := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Beginner,
		Contract: contract(), Sandbox: "bwrap, strict", Trusted: tr}, 120, 40)
	hn.has("TRUSTED MODE")
	for _, tab := range []string{"2", "3", "1"} {
		hn.press(tab)
		hn.has("TRUSTED MODE")
	}
	hn.press("3")
	hn.has("Trusted Mode, on /home/ada/src/proj.", "First fact.", "Second fact.", "Third fact.",
		"Uploads and fetches run in a sandbox (bwrap, strict profile)")
	hn.lacks("Each Git operation runs in its own sandbox")
	hn.press("t")
	hn.has("Trusted: Git on /home/ada/src/proj as you")

	// Managed Mode has its own name and speaks of no sandbox but in its
	// facts.
	man := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Beginner, Sandbox: "none: Managed Mode has no sandbox",
		Trusted: &Trusted{Path: `C:\src\proj`, Facts: tr.Facts, Managed: true}}, 120, 40)
	man.has("MANAGED MODE")
	man.press("3")
	man.has(`Managed Mode, on C:\src\proj.`, "Third fact.")
	man.lacks("sandbox", "Trusted")
	man.press("t")
	man.has(`Managed: Gitbox's own Git on C:\src\proj`, "none: Managed Mode has no sandbox")

	// At the smallest size the top bar keeps it, a long repository name
	// notwithstanding.
	tr2 := *tr
	narrow := newHarness(t, Options{Repo: strings.Repeat("long-repository-name/", 4), App: &fakeWorkspace{st: status()}, LevelChosen: true,
		Level: config.Beginner, Contract: contract(), Trusted: &tr2}, 80, 24)
	narrow.has("TRUSTED MODE")

	iso := newHarness(t, Options{App: &fakeWorkspace{st: status()}, LevelChosen: true, Level: config.Advanced,
		Contract: contract()}, 120, 40)
	iso.lacks("TRUSTED MODE")
	iso.press("3")
	iso.has("Each Git operation runs in its own sandbox", "Isolated: each operation in its own sandbox")
}

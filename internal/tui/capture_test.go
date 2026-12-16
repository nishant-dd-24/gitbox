package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// PLAN 15.6: every view is drawn at 80×24, 120×40 and 200×60 with
// realistic and extreme content, each frame is held to exact size by the
// harness, and audited against the design rules' bans. With
// GITBOX_TUI_CAPTURES set, the frames are written there to be read.

var captureSizes = [][2]int{{80, 24}, {120, 40}, {200, 60}}

// Words and patterns the rules ban from the screen (UI-DESIGN-RULES §2,
// ui/DESIGN.md §5), and text that would be build notes leaking out.
var bannedCopy = []*regexp.Regexp{
	regexp.MustCompile(`\bSubmit\b`), regexp.MustCompile(`\bOK\b`), regexp.MustCompile(`(?i)\bclick here\b`),
	regexp.MustCompile(`(?i)something went wrong`), regexp.MustCompile(`(?i)\blorem\b`), regexp.MustCompile(`John Doe`),
	regexp.MustCompile(`(?i)\bseamless`), regexp.MustCompile(`(?i)supercharge`), regexp.MustCompile(`(?i)next-generation`),
	regexp.MustCompile(`[\[(](New|Beta|Live|Active|Modified)[\])]`),
	regexp.MustCompile(`\b(TODO|FIXME|XXX)\b`), regexp.MustCompile(`\bD-0\d\d\b`), regexp.MustCompile(`\bPLAN \d`),
}

// audit returns each ban the frame breaks. Content from the user's
// repository is exempt where named in allow (a file may be called OK).
func audit(frame []string, allow ...string) []string {
	var bad []string
	for i, line := range frame {
		l := line
		for _, a := range allow {
			l = strings.ReplaceAll(l, a, "")
		}
		for _, re := range bannedCopy {
			if m := re.FindString(l); m != "" {
				bad = append(bad, fmt.Sprintf("line %d: banned %q: %s", i, m, strings.TrimSpace(line)))
			}
		}
		for _, r := range l {
			if (r >= 0x1F000 && r <= 0x1FAFF) || r == 0xFE0F || (r >= 0x2600 && r <= 0x26FF) {
				bad = append(bad, fmt.Sprintf("line %d: emoji %U: %s", i, r, strings.TrimSpace(line)))
			}
		}
		// A decorative uppercase micro-label: a line of capitals alone.
		if t := strings.TrimSpace(l); len([]rune(t)) >= 3 && strings.IndexFunc(t, unicode.IsLower) < 0 &&
			strings.IndexFunc(t, unicode.IsUpper) >= 0 && strings.IndexFunc(t, unicode.IsDigit) < 0 {
			bad = append(bad, fmt.Sprintf("line %d: a line of capitals: %s", i, t))
		}
	}
	return bad
}

func TestAuditCatchesBans(t *testing.T) {
	for _, l := range []string{"Press OK", "  SETTINGS  ", "Done 🎉", "Status (Live)", "Something went wrong", "see D-061"} {
		if len(audit([]string{l})) == 0 {
			t.Errorf("audit passed %q", l)
		}
	}
	if b := audit([]string{"Saved checkpoint 1a2b3c on main.", "NOT ENFORCED  memory limit", "↑2 ↓0 · ✓ main"}); len(b) != 0 {
		t.Errorf("audit failed plain lines: %v", b)
	}
}

// Realistic and extreme content (UI-DESIGN-RULES §4).
func longPath(i int) string {
	return fmt.Sprintf("services/payments-reconciliation/internal/adapters/razorpay/settlement_batches/2027/q1/batch_%03d_report_generator.go", i)
}

func manyFiles() []gitop.File {
	f := []gitop.File{
		{Path: "docs/रिपोर्ट/सारांश.md", Kind: gitop.KindUntracked},
		{Path: "docs/تقرير-الربع-الثالث.md", Kind: gitop.KindUntracked},
		{Path: "设计/界面/主窗口.txt", Index: ".", Worktree: "M", Kind: gitop.KindChanged},
		{Path: "go.mod", Index: "U", Worktree: "U", Kind: gitop.KindConflict},
		{Path: "internal/new_name.go", Orig: "internal/old_name.go", Index: "R", Worktree: ".", Kind: gitop.KindRenamed},
	}
	for i := 0; i < 150; i++ {
		f = append(f, gitop.File{Path: longPath(i), Index: ".", Worktree: "M", Kind: gitop.KindChanged})
	}
	return f
}

var longMessage = "Reconcile Razorpay settlements for 31/03/2027 (₹12,45,678.90) " + strings.Repeat("and keep the ledger's running balance in step with each payout batch ", 7)

type scenario struct {
	name  string
	level string
	run   func(t *testing.T, w, h int) *harness
}

func captureScenarios() []scenario {
	when := time.Date(2027, 3, 31, 18, 45, 0, 0, time.Local)
	base := func(st *gitop.Status, level string) Options {
		return Options{App: &fakeWorkspace{st: st}, Level: level, LevelChosen: true, Repo: "nishant-dd-24/payments-reconciliation-service", Sandbox: "bwrap, strict profile", Version: "gitbox 0.2.0"}
	}
	many := &gitop.Status{Branch: "feature/settlement-batches-for-quarter-end-reconciliation", Head: strings.Repeat("c", 40),
		Upstream: "origin/feature/settlement-batches-for-quarter-end-reconciliation", Ahead: 12, Behind: 3, Files: manyFiles()}
	var out []scenario
	add := func(name, level string, f func(t *testing.T, w, h int) *harness) {
		out = append(out, scenario{name, level, f})
	}
	add("level-question", config.Beginner, func(t *testing.T, w, h int) *harness {
		o := base(status(), config.Beginner)
		o.LevelChosen = false
		return newHarness(t, o, w, h)
	})
	for _, lv := range []string{config.Beginner, config.Expert} {
		add("workbench-empty", lv, func(t *testing.T, w, h int) *harness {
			return newHarness(t, base(&gitop.Status{Branch: "main", Head: strings.Repeat("a", 40)}, lv), w, h)
		})
		add("workbench-one", lv, func(t *testing.T, w, h int) *harness {
			st := status()
			st.Files = st.Files[:1]
			return newHarness(t, base(st, lv), w, h)
		})
		add("workbench-many", lv, func(t *testing.T, w, h int) *harness {
			return newHarness(t, base(many, lv), w, h)
		})
		add("workbench-many-scrolled", lv, func(t *testing.T, w, h int) *harness {
			hn := newHarness(t, base(many, lv), w, h)
			for i := 0; i < 140; i++ {
				hn.press("down")
			}
			return hn
		})
	}
	add("diff", config.Advanced, func(t *testing.T, w, h int) *harness {
		ws := diffWorkspace()
		o := base(ws.st, config.Advanced)
		o.App = ws
		hn := newHarness(t, o, w, h)
		hn.press("enter")
		return hn
	})
	add("checkpoint", config.Beginner, func(t *testing.T, w, h int) *harness {
		p := cpPlan()
		p.Suggestion = longMessage
		o := base(status(), config.Beginner)
		o.App = &fakeWorkspace{st: status(), cpPlan: p}
		hn := newHarness(t, o, w, h)
		hn.press("c")
		return hn
	})
	add("branches", config.Advanced, func(t *testing.T, w, h int) *harness {
		var bs []gitop.Branch
		bs = append(bs, gitop.Branch{Name: "main", Current: true, Upstream: "origin/main", Ahead: 2})
		for i := 0; i < 40; i++ {
			bs = append(bs, gitop.Branch{Name: fmt.Sprintf("nishant/PAY-%d-fix-settlement-rounding-for-quarter-end-reconciliation-of-razorpay-payouts", 4100+i), Behind: i, Gone: i%7 == 0})
		}
		bs = append(bs, gitop.Branch{Name: "origin/main", Remote: true})
		o := base(status(), config.Advanced)
		o.App = &fakeWorkspace{st: status(), branches: &gitop.Branches{Branches: bs, Default: "main"}}
		hn := newHarness(t, o, w, h)
		hn.press("b")
		return hn
	})
	add("activity", config.Beginner, func(t *testing.T, w, h int) *harness {
		var cs []gitop.Commit
		for i := 0; i < 60; i++ {
			cs = append(cs, gitop.Commit{ID: fmt.Sprintf("%08x%032x", 0x9f3a17c2+i*7919, i+1), When: when.Unix() - int64(i)*3600, Subject: longMessage[:min(len(longMessage), 40+i*8)]})
		}
		o := base(status(), config.Beginner)
		o.App = &fakeWorkspace{st: status(), log: &gitop.Log{Commits: cs, More: true}}
		o.Activity = func(int) ([]activity.Entry, int, error) {
			return []activity.Entry{
				{Time: when, Op: "upload", Summary: "Uploaded " + many.Branch + " to GitHub", Branch: many.Branch, Where: activity.GitHub, Reversible: activity.No, Undo: "GitHub keeps what was uploaded."},
				{Time: when, Op: "save", Summary: "Saved a checkpoint: " + longMessage, Where: activity.Local, Reversible: activity.Reversible, Undo: "gitbox git nishant-dd-24/payments-reconciliation-service revert ID"},
			}, 0, nil
		}
		hn := newHarness(t, o, w, h)
		hn.press("2")
		return hn
	})
	for _, lv := range []string{config.Beginner, config.Expert} {
		add("inspector", lv, func(t *testing.T, w, h int) *harness {
			o := base(status(), lv)
			o.Contract, o.Ledger = contract(), &Ledger{}
			o.Notes = &Notes{}
			o.Notes.Write([]byte("gitbox: NOT ENFORCED in this session: cgroup-memory\n"))
			hn := newHarness(t, o, w, h)
			hn.send(teardownMsg{teardown(true)})
			hn.press("3")
			return hn
		})
	}
	add("recovery", config.Beginner, func(t *testing.T, w, h int) *harness {
		var snaps []Snapshot
		for i := 0; i < 30; i++ {
			snaps = append(snaps, Snapshot{ID: fmt.Sprintf("20270331T1845%02dZ-%08x", i, i), When: when.Add(-time.Duration(i) * time.Hour),
				Why: "taken before a Git operation", Summary: "152 files, 4.2 MiB, branch " + many.Branch, Usable: i != 3, Problem: "its list of files cannot be read"})
		}
		o := base(status(), config.Beginner)
		o.Recovery = &fakeRecovery{st: &RecoveryState{Snapshots: snaps, Interrupted: []string{"A session on " + many.Branch + " ended without cleaning up; its work is kept."}}}
		hn := newHarness(t, o, w, h)
		hn.press("R")
		return hn
	})
	add("help", config.Advanced, func(t *testing.T, w, h int) *harness {
		hn := newHarness(t, base(status(), config.Advanced), w, h)
		hn.press("?")
		return hn
	})
	add("palette", config.Advanced, func(t *testing.T, w, h int) *harness {
		hn := newHarness(t, base(status(), config.Advanced), w, h)
		hn.press(":")
		return hn
	})
	add("gate", config.Beginner, func(t *testing.T, w, h int) *harness {
		return newHarness(t, Options{Blocked: []string{"cannot start a strict session:", "bwrap: user namespaces are off (kernel.apparmor_restrict_unprivileged_userns = 1); see gitbox --check"}}, w, h)
	})
	return out
}

func TestCaptures(t *testing.T) {
	dir := os.Getenv("GITBOX_TUI_CAPTURES")
	// Text from the repository that is not Gitbox's own words.
	allow := []string{"payments-reconciliation", "Razorpay"}
	for _, sz := range captureSizes {
		for _, sc := range captureScenarios() {
			name := fmt.Sprintf("%dx%d/%s-%s", sz[0], sz[1], sc.name, sc.level)
			t.Run(name, func(t *testing.T) {
				hn := sc.run(t, sz[0], sz[1])
				frame := hn.screen() // exact width and height, or it fails
				for _, b := range audit(frame, allow...) {
					t.Error(b)
				}
				if dir != "" {
					p := filepath.Join(dir, name+".txt")
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(strings.Join(frame, "\n")+"\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

// What reading the captures found, kept fixed.
func TestReadableAtEverySize(t *testing.T) {
	for _, sz := range captureSizes {
		var many *scenario
		for _, sc := range captureScenarios() {
			if sc.name == "workbench-many" && sc.level == config.Beginner {
				many = &sc
			}
		}
		// A long path keeps its file name; a rename keeps both names.
		hn := many.run(t, sz[0], sz[1])
		hn.has("batch_000_report_generator.go", "old_name.go → internal/new_name.go")
		// The upload line wraps rather than hiding how far apart the branches are.
		hn.has("12 checkpoints not uploaded, 3 checkpoints to get.")

		// Help wraps; it never cuts a key's description.
		hn = newHarness(t, Options{App: &fakeWorkspace{st: status()}, Level: config.Advanced, LevelChosen: true}, sz[0], sz[1])
		hn.press("?")
		hn.has("d to delete", "review")
		hn.lacks("…")
	}
	// A view longer than the screen says how much is below.
	o := Options{App: &fakeWorkspace{st: status()}, Level: config.Expert, LevelChosen: true, Contract: contract()}
	hn := newHarness(t, o, 80, 24)
	hn.send(teardownMsg{teardown(true)})
	hn.press("3")
	hn.has("more lines below")
	hn.press("pgdown", "pgdown", "pgdown")
	hn.lacks("more lines below")
}

func TestElide(t *testing.T) {
	for _, c := range []struct {
		in   string
		w    int
		want string
	}{
		{"short.go", 20, "short.go"},
		{"internal/adapters/razorpay/batch_001.go", 20, "intern…/batch_001.go"},
		{"设计/界面/主窗口.txt", 10, "设…口.txt"},
		{"abc", 1, "a"},
	} {
		got := elide(c.in, c.w)
		if got != c.want {
			t.Errorf("elide(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
		if w := ansi.StringWidth(got); w > c.w {
			t.Errorf("elide(%q, %d) is %d cells", c.in, c.w, w)
		}
	}
}

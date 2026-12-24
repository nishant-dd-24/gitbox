//go:build !windows

package cli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/session"
	"github.com/nishant-dd-24/gitbox/internal/tui"
)

// capWords names each protection the way the Inspector shows it.
var capWords = map[profile.Capability]string{
	profile.UserNS:       "its own user namespace",
	profile.MountNS:      "its own view of the file system",
	profile.PIDNS:        "cannot see your other programs",
	profile.NetNS:        "its own network, with no way out but Gitbox's",
	profile.IPCNS:        "its own shared memory",
	profile.UTSNS:        "its own host name",
	profile.NoNewPrivs:   "cannot gain privileges",
	profile.NoCaps:       "no special privileges",
	profile.NoNestedUser: "cannot make further sandboxes",
	profile.SysFilter:    "Gitbox's system-call filter",
	profile.TmpfsSize:    "size limit on its temporary files",
	profile.FileLimit:    "limit on open files",
	profile.Unprivileged: "sandbox tool runs without root",
	profile.Egress:       "network only to allowed hosts, through Gitbox",
	profile.RuntimeDir:   "private memory-backed working directory",
	profile.MemoryLimit:  "memory limit",
	profile.PidsLimit:    "limit on the number of programs",
	profile.CPULimit:     "CPU limit",
	profile.CgroupKill:   "every program it starts ends with it",
	profile.FreshPTY:     "never sees your terminal",
}

func capWord(c profile.Capability) string {
	if w, ok := capWords[c]; ok {
		return w + " (" + string(c) + ")"
	}
	return string(c)
}

// uiContract is what the Inspector shows of the chosen backend and
// profile: what the host check found when Gitbox started, never a claim
// about a sandbox that has not run.
func uiContract(sel *backend.Selected, cfg *config.Config, now time.Time) *tui.Contract {
	prof, err := profile.Get(profile.Name(cfg.Profile))
	if err != nil || sel == nil {
		return nil
	}
	c := &tui.Contract{Backend: sel.Backend.Name(), Profile: cfg.Profile, Checked: now}
	unenforced := map[profile.Capability]bool{}
	for _, u := range sel.Verdict.Unenforced {
		unenforced[u] = true
	}
	for _, cp := range prof.Required.Sorted() {
		c.Rows = append(c.Rows, tui.ContractRow{What: capWord(cp), Enforced: true})
	}
	for _, cp := range prof.BestEffort.Sorted() {
		c.Rows = append(c.Rows, tui.ContractRow{What: capWord(cp), Enforced: !unenforced[cp]})
	}
	c.Limits = limitWords(cfg.Limits)
	return c
}

func limitWords(l config.Limits) []string {
	var w []string
	add := func(on bool, f string, a ...any) {
		if on {
			w = append(w, fmt.Sprintf(f, a...))
		}
	}
	add(l.MemoryMiB > 0, "Memory: %d MiB.", l.MemoryMiB)
	add(l.CPUs > 0, "CPUs: %g.", l.CPUs)
	add(l.Pids > 0, "Programs at once: %d.", l.Pids)
	add(l.TmpfsMiB > 0, "Temporary files: %d MiB.", l.TmpfsMiB)
	add(l.OpenFiles > 0, "Open files: %d.", l.OpenFiles)
	add(l.TimeoutMinutes > 0, "An operation is stopped after %d minutes.", l.TimeoutMinutes)
	add(l.IdleTimeoutMinutes > 0, "An operation is stopped after %d minutes with no output.", l.IdleTimeoutMinutes)
	if len(w) > 0 {
		w = append(w, "A limit applies only where its protection above is enforced.")
	}
	return w
}

// uiTeardown turns a session's teardown report into the Inspector's.
func uiTeardown(r session.TeardownReport) tui.Teardown {
	t := tui.Teardown{What: r.What, Ended: r.Ended, Destroyed: r.Destroyed}
	for _, s := range r.Steps {
		t.Steps = append(t.Steps, tui.TeardownStep{Name: s.Name, State: s.State, Tries: s.Tries, Err: s.Err})
	}
	return t
}

// uiDiagnose runs the host check again, as gitbox --check does, and
// returns its report.
func uiDiagnose(ctx context.Context, opts *Options, cfg *config.Config, env Env) func() ([]string, error) {
	return func() ([]string, error) {
		var out bytes.Buffer
		e := env
		e.Stdout, e.Stderr = &out, &out
		code := runCheck(ctx, opts, cfg, e)
		lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
		if code != ExitOK {
			lines = append(lines, fmt.Sprintf("The host check found a problem (exit status %d).", code))
		}
		return lines, nil
	}
}

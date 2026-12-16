package runtimedir

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MetaFile is the session metadata file inside a runtime directory.
const MetaFile = "session.json"

// Meta identifies the supervisor that owns a runtime directory, so a later
// Gitbox can tell a live session from one whose supervisor died (DESIGN §7).
// A PID alone is not enough: PIDs are reused, so the process start time
// (clock ticks since boot, /proc/<pid>/stat field 22) is recorded too.
type Meta struct {
	SessionID       string    `json:"session_id"`
	SupervisorPID   int       `json:"supervisor_pid"`
	SupervisorStart uint64    `json:"supervisor_start"`
	Created         time.Time `json:"created"`
	Workspace       string    `json:"workspace,omitempty"`
	Backend         string    `json:"backend,omitempty"`
	Cgroup          string    `json:"cgroup,omitempty"` // session cgroup directory, if any
	// FilterHash is the SHA-256 of the sandbox's system call filter, and
	// Debugging whether it lets ptrace through (D-038).
	FilterHash string `json:"filter_hash,omitempty"`
	Debugging  bool   `json:"debugging,omitempty"`
	// InstallScripts is "on" or "off" (D-044).
	InstallScripts string `json:"install_scripts,omitempty"`
	// Credential says which GitHub credential the session signed in
	// with, never the credential itself, so that a sweep after a crash
	// can say what GitHub still accepts (D-081).
	Credential *Credential `json:"credential,omitempty"`
	// Mode is ModeIsolated or ModeTrusted (D-071); empty in a file
	// written before modes existed, which was Isolated.
	Mode string `json:"mode,omitempty"`
	// Repo is a Trusted Mode session's repository, by its path, for the
	// report after a crash.
	Repo string `json:"repo,omitempty"`
	// SignIn is a Trusted session's sign-in policy, "session" or
	// "every-operation" (D-079).
	SignIn string `json:"sign_in,omitempty"`
}

// Modes recorded in session.json and the journal (D-071).
const (
	ModeIsolated = "isolated"
	ModeTrusted  = "trusted"
)

// ModeName is the session's mode, Isolated when none was recorded.
func (m Meta) ModeName() string {
	if m.Mode == "" {
		return ModeIsolated
	}
	return m.Mode
}

// Credential describes a session's GitHub credential without its
// secret: its kind and the expiry GitHub reported at sign-in.
type Credential struct {
	Kind    string    `json:"kind"`
	Expires time.Time `json:"expires,omitempty"` // zero when GitHub reported none
}

// NewMeta describes the calling process as the session's supervisor.
func NewMeta(id, workspace, backend string) (Meta, error) {
	start, err := ProcessStart(os.Getpid())
	if err != nil {
		return Meta{}, err
	}
	return Meta{SessionID: id, SupervisorPID: os.Getpid(), SupervisorStart: start,
		Created: time.Now().UTC(), Workspace: workspace, Backend: backend}, nil
}

// WriteMeta records m in the directory (0600, never overwriting).
func (d *Dir) WriteMeta(m Meta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(d.Join(MetaFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadMeta reads base/<id>/session.json.
func ReadMeta(base, id string) (Meta, error) {
	var m Meta
	b, err := os.ReadFile(filepath.Join(base, id, MetaFile))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s: %w", MetaFile, err)
	}
	if m.SessionID != id || m.SupervisorPID <= 0 {
		return m, fmt.Errorf("%s does not describe session %s", MetaFile, id)
	}
	return m, nil
}

// ProcessStart returns the start time of pid in clock ticks since boot.
func ProcessStart(pid int) (uint64, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	// The command name (field 2) may contain spaces and parentheses; the
	// remaining fields follow the last ')'.
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, errors.New("malformed /proc stat")
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0, errors.New("malformed /proc stat")
	}
	return strconv.ParseUint(f[19], 10, 64) // field 22
}

// SupervisorAlive reports whether the process recorded in m still runs.
// A reused PID has a different start time and counts as dead.
func (m Meta) SupervisorAlive() bool {
	return ProcessRunning(m.SupervisorPID, m.SupervisorStart)
}

// ProcessRunning reports whether pid is still the process that started at
// start and has not exited. A zombie has exited: only its parent has yet
// to collect its status.
func ProcessRunning(pid int, start uint64) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return false
	}
	got, err := strconv.ParseUint(f[19], 10, 64)
	return err == nil && got == start && f[0] != "Z" && f[0] != "X"
}

// Stale describes a runtime directory left by a dead supervisor.
type Stale struct {
	ID     string
	Path   string
	Meta   *Meta // nil if the metadata was missing or invalid
	Reason string
	Err    error // set if removal failed
}

// orphanGrace is how long a runtime directory without metadata is left
// alone: a session creates the directory and writes session.json
// immediately afterwards.
const orphanGrace = time.Minute

// Sweep removes runtime directories whose supervisor no longer runs and
// returns what it found. Directories of live sessions are never touched.
// With dryRun, nothing is removed.
func Sweep(base string, dryRun bool) ([]Stale, error) {
	return SweepUnless(base, dryRun, nil)
}

// SweepUnless is Sweep, except that a stale directory for which keep
// returns an error is left in place with that error, so the next sweep
// tries again (a container of that session that could not be removed
// still has it mounted).
func SweepUnless(base string, dryRun bool, keep map[string]error) ([]Stale, error) {
	if err := checkPrivateDir(base); err != nil {
		return nil, err
	}
	ids, err := List(base)
	if err != nil {
		return nil, err
	}
	var out []Stale
	for _, id := range ids {
		p := filepath.Join(base, id)
		m, err := ReadMeta(base, id)
		var reason string
		switch {
		case err == nil && m.SupervisorAlive():
			continue
		case err == nil:
			reason = fmt.Sprintf("supervisor %d is gone", m.SupervisorPID)
		default:
			fi, serr := os.Lstat(p)
			if serr != nil || time.Since(fi.ModTime()) < orphanGrace {
				continue
			}
			reason = "no valid session metadata: " + err.Error()
		}
		st := Stale{ID: id, Path: p, Reason: reason}
		if err == nil {
			st.Meta = &m
		}
		if kerr := keep[id]; kerr != nil {
			st.Err = kerr
		} else if !dryRun {
			if err := checkPrivateDir(p); err != nil {
				st.Err = err
			} else {
				st.Err = (&Dir{Path: p}).Remove()
			}
		}
		out = append(out, st)
	}
	return out, nil
}

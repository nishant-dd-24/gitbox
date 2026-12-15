// Package bwrap implements the Bubblewrap backend (SRS §5.2).
package bwrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/hostcheck"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

// InsideBinary is where the gitbox executable is bound inside the sandbox.
const InsideBinary = "/run/gitbox/gitbox"

// MinVersion is the oldest bwrap with --disable-userns.
var MinVersion = [3]int{0, 8, 0}

// Backend is the Bubblewrap backend.
type Backend struct {
	Facts *hostcheck.Facts
	// Supervisor lists capabilities provided by Gitbox itself on top of
	// what bwrap enforces (egress proxy, pty, cgroups...). They are added
	// only when the host facts allow them.
	Supervisor func(*hostcheck.Facts) []backend.Finding

	path    string
	version [3]int
	self    string
	cached  *backend.Capabilities
}

// New returns a bwrap backend using the given host facts.
func New(f *hostcheck.Facts, supervisor func(*hostcheck.Facts) []backend.Finding) *Backend {
	return &Backend{Facts: f, Supervisor: supervisor}
}

// Name implements backend.Backend.
func (b *Backend) Name() string { return "bwrap" }

var versionRe = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)

// ParseVersion extracts a semantic version from `bwrap --version` output.
func ParseVersion(s string) ([3]int, error) {
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return [3]int{}, fmt.Errorf("cannot parse bwrap version from %q", strings.TrimSpace(s))
	}
	var v [3]int
	for i := 0; i < 3; i++ {
		if m[i+1] != "" {
			v[i], _ = strconv.Atoi(m[i+1])
		}
	}
	return v, nil
}

func versionLess(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Detect implements backend.Backend.
func (b *Backend) Detect(ctx context.Context) error {
	p, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("bwrap not found in PATH (install the bubblewrap package)")
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSetuid != 0 {
		return fmt.Errorf("%s is setuid root; Gitbox requires unprivileged bwrap using user namespaces", p)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "--version").Output()
	if err != nil {
		return fmt.Errorf("bwrap --version: %w", err)
	}
	v, err := ParseVersion(string(out))
	if err != nil {
		return err
	}
	if versionLess(v, MinVersion) {
		return fmt.Errorf("bwrap %d.%d.%d is too old; %d.%d.%d or newer is required for --disable-userns",
			v[0], v[1], v[2], MinVersion[0], MinVersion[1], MinVersion[2])
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot locate gitbox executable: %w", err)
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	b.path, b.version, b.self = p, v, self
	return nil
}

// Path returns the resolved bwrap path (after Detect).
func (b *Backend) Path() string { return b.path }

// Version returns the detected version (after Detect).
func (b *Backend) Version() [3]int { return b.version }

// Self is the gitbox executable bound into sandboxes.
func (b *Backend) Self() string { return b.self }

// RuntimeLinks returns bwrap arguments recreating /bin, /sbin, /lib* as on
// the host: symlinks into /usr on merged-usr systems, read-only binds
// otherwise. root is "/" except in tests.
func RuntimeLinks(root string) []string {
	var args []string
	for _, d := range []string{"/bin", "/sbin", "/lib", "/lib64", "/lib32", "/libx32"} {
		p := filepath.Join(root, d)
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if t, err := os.Readlink(p); err == nil {
				args = append(args, "--symlink", t, d)
			}
		} else if fi.IsDir() {
			args = append(args, "--ro-bind", d, d)
		}
	}
	return args
}

const probeTmpfsBytes = 1 << 20

// probeArgs builds the minimal sandbox used by the capability probe.
func (b *Backend) probeArgs() []string {
	args := []string{
		"--unshare-user", "--unshare-all", "--disable-userns",
		"--die-with-parent", "--new-session", "--cap-drop", "ALL", "--clearenv",
		"--ro-bind", "/usr", "/usr",
	}
	args = append(args, RuntimeLinks("/")...)
	args = append(args,
		"--proc", "/proc", "--dev", "/dev",
		"--size", strconv.Itoa(probeTmpfsBytes), "--tmpfs", "/tmp",
		"--tmpfs", "/run",
		"--ro-bind", b.self, InsideBinary,
		"--remount-ro", "/",
		"--", InsideBinary, "__probe", "/tmp",
	)
	return args
}

// Capabilities implements backend.Backend by launching a probe sandbox and
// checking what the kernel actually provides inside it.
// The result is cached for the lifetime of the Backend.
func (b *Backend) Capabilities(ctx context.Context) (backend.Capabilities, error) {
	if b.cached != nil {
		return *b.cached, nil
	}
	caps, err := b.probeCapabilities(ctx)
	if err == nil {
		b.cached = &caps
	}
	return caps, err
}

func (b *Backend) probeCapabilities(ctx context.Context) (backend.Capabilities, error) {
	caps := backend.Capabilities{Set: profile.Set{}}
	if b.path == "" {
		if err := b.Detect(ctx); err != nil {
			return caps, err
		}
	}
	add := func(c profile.Capability, ok bool, detail string) {
		caps.Findings = append(caps.Findings, backend.Finding{Capability: c, OK: ok, Detail: detail})
		if ok {
			caps.Set[c] = true
		}
	}
	add(profile.Unprivileged, true, fmt.Sprintf("bwrap %d.%d.%d at %s, not setuid", b.version[0], b.version[1], b.version[2], b.path))

	rep, err := b.runProbe(ctx)
	if err != nil {
		hint := ""
		if b.Facts != nil {
			if h := b.Facts.UserNSHint(); h != "" {
				hint = " (" + h + ")"
			}
		}
		return caps, fmt.Errorf("bwrap probe sandbox failed: %w%s", err, hint)
	}
	host, err := verify.HostNamespaces()
	if err != nil {
		return caps, err
	}
	nsCap := map[string]profile.Capability{
		"user": profile.UserNS, "mnt": profile.MountNS, "pid": profile.PIDNS,
		"net": profile.NetNS, "ipc": profile.IPCNS, "uts": profile.UTSNS,
	}
	for _, f := range verify.CheckNamespaces(rep, host, []string{"user", "mnt", "pid", "net", "ipc", "uts"}) {
		ns := strings.TrimPrefix(f.Check, "ns-")
		add(nsCap[ns], f.OK, f.Detail)
	}
	// A PID namespace only counts if host processes are invisible, a
	// network namespace only if loopback is the sole interface.
	if f := verify.CheckPids(rep, 4); !f.OK {
		delete(caps.Set, profile.PIDNS)
		add(profile.PIDNS, false, f.Detail)
	}
	if f := verify.CheckNetwork(rep); !f.OK {
		delete(caps.Set, profile.NetNS)
		add(profile.NetNS, false, f.Detail)
	}
	privs := verify.CheckPrivileges(rep)
	nnp, capsOK := true, true
	for _, f := range privs {
		switch {
		case f.Check == "no-new-privs":
			nnp = f.OK
		case !f.OK:
			capsOK = false
		}
	}
	add(profile.NoNewPrivs, nnp, "NoNewPrivs="+rep.Status["NoNewPrivs"])
	add(profile.NoCaps, capsOK, "CapEff="+rep.Status["CapEff"]+" CapBnd="+rep.Status["CapBnd"])
	nf := verify.CheckNestedUserNS(rep)
	add(profile.NoNestedUser, nf.OK, nf.Detail)
	tf := verify.CheckTmpfsSize(rep, map[string]uint64{"/tmp": probeTmpfsBytes})
	add(profile.TmpfsSize, tf.Err() == nil, tf[0].Detail)

	if b.Facts != nil {
		if b.Facts.RuntimeErr == nil {
			add(profile.RuntimeDir, true, b.Facts.RuntimeBase)
		} else {
			add(profile.RuntimeDir, false, b.Facts.RuntimeErr.Error())
		}
		if b.Supervisor != nil {
			for _, f := range b.Supervisor(b.Facts) {
				add(f.Capability, f.OK, f.Detail)
			}
		}
	}
	return caps, nil
}

func (b *Backend) runProbe(ctx context.Context) (*verify.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.path, b.probeArgs()...)
	cmd.Env = []string{}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	var rep verify.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		return nil, fmt.Errorf("probe output: %w", err)
	}
	return &rep, nil
}

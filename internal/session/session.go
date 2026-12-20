// Package session runs one Gitbox session end to end: workspace, runtime
// directory, sandbox start, verification, the user's command, and cleanup
// (SRS §8). Every resource it creates is released on every exit path, and
// cleanup is verified, not assumed.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/backend"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/egress"
	"github.com/nishant-dd-24/gitbox/internal/fdpass"
	"github.com/nishant-dd-24/gitbox/internal/gitprep"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/profile"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
	"github.com/nishant-dd-24/gitbox/internal/workspace"
)

// NewID returns a random 16-hex-digit session id.
func NewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Params describe a session.
type Params struct {
	// Backend runs the sandbox; it has passed Detect and the profile.
	Backend     backend.SessionBackend
	Config      *config.Config
	Repo        string   // OWNER/REPO, or "" for the default workspace
	Command     []string // inside the sandbox; default: the login shell
	RuntimeBase string   // from runtimedir.Base
	// StaleRemovers remove what a dead session of each backend left
	// running, by backend name, before its runtime directory is swept.
	StaleRemovers map[string]backend.StaleRemover
	Stdin         *os.File
	Stdout        *os.File
	Stderr        io.Writer // user-facing messages
	Log           *logx.Logger
	// Cgroups makes the session run under its own cgroup with the
	// configured memory, process and CPU limits, for a backend whose
	// limits are applied by the supervisor. When set, failing to create
	// or verify the cgroup aborts the session.
	Cgroups bool
	// Limits are the limits a backend that applies its own enforces
	// (BackendLimits); zero fields are not requested.
	Limits backend.Limits
	// AllowDebugging lets ptrace and process_vm_* through the sandbox's
	// system call filter for this session only (`--allow-debugging`,
	// D-038). It is never read from the configuration.
	AllowDebugging bool
	// InstallScripts lets package managers run install scripts. When it is
	// false the session sets installScriptsOffEnv (D-044); the caller
	// chooses it from the profile and the per-session flags.
	InstallScripts bool
	// InstallScriptsByFlag says the choice came from a flag rather than the
	// profile, so the notice can say so.
	InstallScriptsByFlag bool
	// EgressResolve replaces the egress proxy's name resolver; nil uses
	// the system resolver. Only tests set it, to name hosts that resolve
	// to forbidden addresses.
	EgressResolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// SignIn replaces the device flow built from the configuration, and
	// GitHubURL the broker's upstream (default https://github.com). Only
	// tests set them, to use a fake GitHub.
	SignIn    *auth.Flow
	GitHubURL string
	// SignInCode, when set, hears the device code as soon as GitHub gives
	// it, and nil once the sign-in has ended either way, so an interface can show
	// the code while the session waits. The code is also written to
	// Stderr, as always.
	SignInCode func(*auth.Code)
	// Teardown, when set, hears every cleanup step's result once the
	// session's cleanup has run, so an interface can show how the
	// sandbox was taken apart (PLAN 15.5).
	Teardown func(TeardownReport)
	// Upload makes this a recovery upload session (PLAN 12.7, D-052).
	Upload *Upload
	// GitOp makes this a Git operation session (PLAN 13.1, D-053).
	GitOp *GitOp
	// Transfer makes a network GitOp a Trusted Mode network step (D-073):
	// the sandbox gets the transfer repository as /workspace in place of a
	// workspace, and the native repository's objects read-only.
	Transfer *Transfer
	// Courier makes this Trusted Mode's long-lived network sandbox
	// (D-078): signed in once, it carries out fetches and uploads in
	// transfer repositories under Courier.Area until Courier.Close.
	Courier *Courier
}

// helperOnly says whether the sandbox runs only Gitbox's own helper, not
// the user's command: no egress, no install-script notices, no periodic
// snapshots.
func (p *Params) helperOnly() bool { return p.GitOp != nil || p.Courier != nil }

// Transfer is a transfer repository (trusted.Transfer) for one network
// step: Dir is bound read-write as /workspace, Objects read-only at its
// own path. No workspace is opened, no snapshot is taken (the native
// repository's snapshots are Trusted Mode's, D-075) and the helper runs
// `__gitop --transfer`, which does only fetch and push.
type Transfer struct {
	Dir     string
	Objects string
}

// GitOp is one Git operation run by the helper (`__gitop`) in a sandbox
// that has no network, no terminal and no sign-in: the request goes to
// its standard input and Result receives its standard output, at most
// gitop.MaxResultBytes. The workspace is read-only unless Write is set;
// a writing operation is preceded by a recovery snapshot and does not
// run when that snapshot cannot be taken (addendum §10.1). No journal is
// written and no snapshot is taken at the end. Stdin and Stdout of the
// Params are not used.
type GitOp struct {
	Name    string // for the log, e.g. "status"
	Request []byte
	Write   bool
	// Network gives the operation the session's Git broker, after
	// sign-in, and passes its URL to the helper. Not for the default
	// workspace, which has no repository on GitHub.
	Network bool
	Result  *[]byte
}

// ErrNoWorkspace is returned by a Git operation on a repository that has
// no workspace yet.
var ErrNoWorkspace = errors.New("this repository has no workspace yet")

// Upload is a recovery upload. The sandbox gets Dir, staged by
// recovery.Upload.Stage, read-only as /workspace in place of the user's
// workspace, and runs __recoverpush instead of a command; the broker
// allows Grant, once. No journal is written and no snapshot is taken.
// The exit status is __recoverpush's (recovery.PushDone and the rest).
type Upload struct {
	Dir   string
	Grant broker.Grant
}

// BackendLimits are the configured limits a backend can apply itself:
// a limit it cannot enforce is not requested (the profile has already
// allowed running without it, and the user is told).
func BackendLimits(lim config.Limits, enforced profile.Set) backend.Limits {
	var l backend.Limits
	if enforced.Has(profile.MemoryLimit) {
		l.MemoryMiB = lim.MemoryMiB
	}
	if enforced.Has(profile.PidsLimit) {
		l.Pids = lim.Pids
	}
	if enforced.Has(profile.CPULimit) {
		l.CPUs = lim.CPUs
	}
	return l
}

// ErrCleanup reports that the session ended but cleanup was incomplete.
var ErrCleanup = errors.New("cleanup incomplete")

// Run executes a session and returns the command's exit status. A non-nil
// error means the command did not run to completion or cleanup failed.
// A session ended by a termination trigger (signal, terminal closure)
// while the command ran returns 128+signal and no error.
func Run(ctx context.Context, p Params) (code int, err error) {
	// Signals are watched from the start until after cleanup, so no
	// trigger can interrupt cleanup itself.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer watchSignals(cancel)()
	id, err := NewID()
	if err != nil {
		return -1, err
	}
	log := p.Log.WithSession(id)
	m := NewMachine(func(t Transition) {
		if t.Reason != "" {
			log.Debugf("state %s -> %s (%s)", t.From, t.To, t.Reason)
		} else {
			log.Debugf("state %s -> %s", t.From, t.To)
		}
	})
	cleanup := &steps{log: log}
	defer func() {
		reason := "command exited"
		if err != nil {
			reason = err.Error()
		}
		m.Terminate(reason)
		_ = m.To(Cleaning, "")
		results, cerr := cleanup.run()
		if p.Teardown != nil {
			p.Teardown(teardownReport(p, results, cerr == nil))
		}
		if cerr != nil {
			_ = m.To(Failed, cerr.Error())
			fmt.Fprint(p.Stderr, cleanupReport(results))
			if err == nil {
				err = cerr
			}
			return
		}
		_ = m.To(Destroyed, "cleanup verified")
	}()
	_ = m.To(Preflight, "")

	wid, err := workspace.ParseID(p.Repo)
	if err != nil {
		return -1, err
	}
	if err := checkToolchain(p.Config.Toolchain.ExtraROPaths); err != nil {
		return -1, err
	}
	mgr, err := workspace.NewManager(p.Config.WorkspaceRoot)
	if err != nil {
		return -1, err
	}
	// The supervisor will hold a credential: keep other processes of this
	// user from reading its memory or dumping it (DESIGN §10).
	if err := setNonDumpable(); err != nil {
		return -1, err
	}
	if p.Courier != nil && (p.GitOp != nil || p.Upload != nil || p.Transfer != nil || wid.IsDefault()) {
		return -1, errors.New("a courier runs alone, for a repository")
	}
	// Take the workspace before asking the user to sign in, so a second
	// session for the same repository stops here, not after sign-in. A
	// Trusted Mode step works on the user's own repository, which Trusted
	// Mode locks itself (D-074), not on a workspace.
	if p.Transfer == nil && p.Courier == nil {
		release, err := mgr.Lock(wid)
		if err != nil {
			return -1, err
		}
		cleanup.add("release workspace lock", func() error { release(); return nil })
	}
	// The journal is ended last, before the lock is released, so its end
	// record says whether every other step finished (PLAN 9.10).
	journal := openJournal(p, mgr.StateDir, id, wid, log)
	if journal != nil {
		cleanup.add("end session journal", func() error {
			outcome := recovery.EndClean
			if cleanup.failed > 0 {
				outcome = recovery.EndDirty
			}
			return journal.End(outcome)
		})
	}
	var tok *auth.Token
	if wid.IsDefault() {
		_ = m.To(Authenticating, "skipped: default workspace has no repository")
	} else if p.GitOp != nil && !p.GitOp.Network {
		_ = m.To(Authenticating, "skipped: a local Git operation needs no credential")
	} else {
		_ = m.To(Authenticating, "")
		var flow *auth.Flow
		if tok, flow, err = signIn(ctx, p.Config, p.SignIn, p.SignInCode, wid, p.Stderr, log); err != nil {
			return -1, err
		}
		if tok != nil {
			// Steps run last added first: the revocation runs after
			// everything that used the credential has stopped, and
			// before Gitbox erases its own copy.
			cleanup.add("wipe GitHub credential", func() error { return wipeToken(tok) })
			cleanup.add("revoke GitHub credential", func() error { return revokeToken(flow, tok, p.Stderr, log) })
		}
	}
	_ = m.To(Preparing, "")
	ws := &workspace.Workspace{}
	if p.Courier != nil {
		if err := p.Courier.check(); err != nil {
			return -1, err
		}
		ws.Path = p.Courier.Area
		log.Infof("courier for %s, transfer area %s", wid, ws.Path)
	} else if p.Transfer != nil {
		if p.GitOp == nil || !p.GitOp.Network || p.Upload != nil || wid.IsDefault() {
			return -1, errors.New("a transfer repository is only for a network Git operation on a repository")
		}
		if !filepath.IsAbs(p.Transfer.Dir) || !filepath.IsAbs(p.Transfer.Objects) ||
			filepath.Clean(p.Transfer.Dir) != p.Transfer.Dir || filepath.Clean(p.Transfer.Objects) != p.Transfer.Objects {
			return -1, errors.New("transfer repository paths must be clean and absolute")
		}
		ws.Path = p.Transfer.Dir
		log.Infof("git %s through transfer repository %s", p.GitOp.Name, ws.Path)
	} else if p.Upload != nil {
		if wid.IsDefault() {
			return -1, errors.New("the default workspace has no repository to upload to")
		}
		ws.Path = p.Upload.Dir
		log.Infof("recovery upload from %s", ws.Path)
	} else if p.GitOp != nil {
		// An operation never creates a workspace, and works only on one
		// that Gitbox made for this repository.
		found, err := mgr.Existing(wid)
		if errors.Is(err, os.ErrNotExist) {
			return -1, ErrNoWorkspace
		}
		if err != nil {
			return -1, err
		}
		ws = found
		log.Infof("git %s in %s", p.GitOp.Name, ws.Path)
	} else {
		if ws, err = mgr.Open(wid); err != nil {
			return -1, err
		}
		log.Infof("workspace %s at %s (existing: %v)", wid, ws.Path, ws.Existed)
	}

	sweepStale(p.RuntimeBase, p.StaleRemovers, p.Stderr, log)
	rt, err := runtimedir.Create(p.RuntimeBase, id)
	if err != nil {
		return -1, fmt.Errorf("runtime directory: %w", err)
	}
	cleanup.add("remove runtime directory", rt.Remove)
	ident := p.Backend.Identity()
	if p.Cgroups && ident.LimitsBy != backend.LimitsBySupervisor {
		return -1, fmt.Errorf("backend %s applies its own limits; a session cgroup is not used", p.Backend.Name())
	}
	var cg *cgroup.Session
	if p.Cgroups {
		if cg, err = setupCgroup(id, p.Config.Limits, log); err != nil {
			return -1, fmt.Errorf("resource limits: %w", err)
		}
		cleanup.add("remove session cgroup", func() error { return removeCgroup(cg) })
	}
	filter := sysfilter.Options{Debugging: p.AllowDebugging}
	filterHash, err := sysfilter.Hash(filter)
	if err != nil {
		return -1, fmt.Errorf("system call filter: %w", err)
	}
	meta, err := runtimedir.NewMeta(id, wid.String(), p.Backend.Name())
	if cg != nil {
		meta.Cgroup = cg.Path
	}
	meta.FilterHash, meta.Debugging = filterHash, p.AllowDebugging
	meta.Mode = runtimedir.ModeIsolated
	switch {
	case p.Courier != nil:
		meta.Mode, meta.SignIn = runtimedir.ModeTrusted, "session"
	case p.Transfer != nil:
		meta.Mode, meta.SignIn = runtimedir.ModeTrusted, "every-operation"
	}
	meta.InstallScripts = installScriptsState(p.InstallScripts)
	if tok != nil {
		meta.Credential = &runtimedir.Credential{Kind: string(tok.Kind), Expires: tok.Expires.UTC()}
	}
	if err == nil {
		err = rt.WriteMeta(meta)
	}
	if err != nil {
		return -1, fmt.Errorf("session metadata: %w", err)
	}

	// PLAN 9.2: a broker or proxy that stops or fails ends the session
	// with Gitbox's own status; the sandbox would otherwise run on with
	// no network or Git access, or with a component in an unknown state.
	failed := func(what string) func(error) {
		return func(err error) {
			cancel(&Terminated{Reason: what + " failed: " + err.Error(), Code: ExitGitbox})
		}
	}
	sockets := map[string]string{}
	var forward []string
	env := map[string]string{}
	var proxy *egress.Proxy
	if !p.helperOnly() {
		if proxy, err = startEgress(p.Config.Network, rt.Join(egressSocket), p.EgressResolve, log, failed("the egress proxy")); err != nil {
			return -1, fmt.Errorf("egress proxy: %w", err)
		}
		cleanup.add("close egress proxy", proxy.Close)
		sockets[egressInside] = rt.Join(egressSocket)
		forward = append(forward, egressPort+"="+egressInside)
		for k, v := range proxyEnv {
			env[k] = v
		}
	}
	if !p.InstallScripts {
		for k, v := range installScriptsOffEnv {
			env[k] = v
		}
	}
	var gitBroker *broker.Broker
	var brokerEnd *os.File // the sandbox's end of the courier's broker socket
	if p.GitOp != nil && p.GitOp.Network && wid.IsDefault() {
		return -1, errors.New("the default workspace has no repository on GitHub")
	}
	if !wid.IsDefault() && (p.GitOp == nil || p.GitOp.Network) {
		// The courier reaches the broker only through a descriptor it
		// inherits: no socket path leads to the credential (D-078 b).
		var l net.Listener
		if p.Courier != nil {
			sup, sbx, err := fdpass.Pair()
			if err != nil {
				return -1, fmt.Errorf("git broker: %w", err)
			}
			brokerEnd = sbx
			cleanup.add("close broker descriptor", func() error { brokerEnd.Close(); return nil })
			l = fdpass.Listen(sup)
		} else if l, err = net.Listen("unix", rt.Join(gitSocket)); err != nil {
			return -1, fmt.Errorf("git broker: %w", err)
		}
		if gitBroker, err = startBroker(wid, tok, p.GitHubURL, l, p.Config, log, failed("the Git broker")); err != nil {
			l.Close()
			return -1, fmt.Errorf("git broker: %w", err)
		}
		cleanup.add("stop git broker", gitBroker.Close)
		if p.Upload != nil {
			if err := gitBroker.AddGrant(p.Upload.Grant); err != nil {
				return -1, fmt.Errorf("git broker: %w", err)
			}
		}
		if brokerEnd != nil {
			forward = append(forward, gitPort+"=fd:"+strconv.Itoa(sandboxinit.BrokerFD))
		} else {
			sockets[gitInside] = rt.Join(gitSocket)
			forward = append(forward, gitPort+"="+gitInside)
		}
		for k, v := range gitEnv {
			env[k] = v
		}
	}

	insideBin, shell := ident.InsideBinary, ident.Shell
	etc, err := sandboxfs.WriteEtc(rt.Join("etc"), ident.UID, ident.GID, shell)
	if err != nil {
		return -1, err
	}
	cmd := p.Command
	if len(cmd) == 0 {
		cmd = []string{shell}
	}
	switch {
	case p.Courier != nil:
		cmd = []string{insideBin, "__courier", remoteURL(wid)}
	case p.Transfer != nil:
		cmd = []string{insideBin, "__gitop", "--transfer", remoteURL(wid)}
	case p.GitOp != nil && p.GitOp.Network:
		cmd = []string{insideBin, "__gitop", remoteURL(wid)}
	case p.GitOp != nil:
		cmd = []string{insideBin, "__gitop"}
	case p.Upload != nil:
		cmd = []string{insideBin, "__recoverpush", remoteURL(wid), "/workspace"}
	case !wid.IsDefault():
		cmd = gitprep.Args(insideBin, remoteURL(wid), cmd)
	}
	// Added before the terminal and the sandbox, so it runs after both
	// are gone and before the cgroup, the runtime directory and the
	// workspace lock are released (cleanup runs last added first).
	snap := newSnapshotter(p, mgr.StateDir, wid, ws.Path, id, rt.Path, cg, journal, log)
	var started atomic.Bool
	if snap != nil && !p.helperOnly() {
		cleanup.addWithin("save recovery snapshot", snapshotStepTimeout, snapshotAtEnd(snap, started.Load, p.Stderr))
	}
	stdin, stdout := p.Stdin, p.Stdout
	var op *gitOpIO
	if p.Courier != nil {
		cleanup.add("close courier pipes", p.Courier.sandboxClose)
		stdin, stdout = p.Courier.inR, p.Courier.outW
	}
	if p.GitOp != nil {
		if op, err = newGitOpIO(p.GitOp); err != nil {
			return -1, err
		}
		cleanup.add("close git operation pipes", op.close)
		stdin, stdout = op.inR, op.outW
	}
	// PLAN 13.10: with install scripts off, watch the output for a package
	// that needed one, and explain after the session. Added before the
	// terminal's own step, so it runs after the output has drained.
	var hints *scriptHints
	if !p.InstallScripts && !p.helperOnly() && p.Upload == nil {
		hints = &scriptHints{}
		cleanup.add("explain skipped install scripts", func() error {
			if sign := hints.seen(); sign != "" {
				log.Infof("a package looked like it needed its install script (%q)", sign)
				hints.explain(p.Stderr, p.Repo, p.InstallScriptsByFlag)
				return nil
			}
			return skip("no package needed one")
		})
	}
	term, err := newTerminal(stdin, stdout, p.Stderr, hints)
	if err != nil {
		return -1, err
	}
	cleanup.add("restore host terminal", term.close)
	if err := interrupted(ctx); err != nil {
		return -1, err
	}
	lim := p.Config.Limits
	sio := term.configure()
	extraRO := p.Config.Toolchain.ExtraROPaths
	if p.Transfer != nil {
		extraRO = append(append([]string(nil), extraRO...), p.Transfer.Objects)
	}
	if p.Courier != nil {
		extraRO = append(append([]string(nil), extraRO...), p.Courier.Objects)
	}
	launch := backend.Launch{
		ID: id, RunDir: rt.Path, Workspace: ws.Path, WorkspaceReadOnly: p.Upload != nil || (p.GitOp != nil && !p.GitOp.Write), Etc: etc,
		ExtraRO: extraRO, Sockets: sockets, Forward: forward,
		Env:     backend.SandboxEnv(id, shell, os.Getenv("TERM"), env),
		Command: cmd, TmpfsBytes: int64(lim.TmpfsMiB) << 20, NoFile: uint64(lim.OpenFiles),
		PTY: sio.PTY, Debugging: p.AllowDebugging,
		Stdin: sio.Stdin, Stdout: sio.Stdout, Stderr: sio.Stderr,
		Broker: brokerEnd,
	}
	log.Infof("system call filter %s", filterHash[:12])
	if p.AllowDebugging {
		log.Infof("debugging allowed: ptrace and process_vm_readv/writev reach the kernel")
		fmt.Fprintln(p.Stderr, "gitbox: debugging is allowed in this session: debuggers can attach to its processes (--allow-debugging).")
	}
	if !p.helperOnly() {
		installScriptsNotice(p, log)
	}
	if cg != nil {
		launch.Cgroup = cg.Dir()
	}
	if ident.LimitsBy == backend.LimitsByBackend {
		launch.Limits = p.Limits
	}
	if snap != nil {
		snap.template = launch
		if p.GitOp != nil {
			// Addendum §10.1: no checkpoint, no change.
			if _, err := snap.take(ctx, recovery.ReasonBeforeGitOp, recovery.Complete); err != nil {
				return -1, fmt.Errorf("the recovery snapshot before %s could not be taken, so nothing was changed: %w", p.GitOp.Name, err)
			}
		} else {
			snap.reconcile(ctx, mgr.StateDir, wid.Repo, p.Stderr)
		}
	} else if p.GitOp != nil && p.GitOp.Write && p.Transfer == nil {
		if p.Config != nil && !p.Config.Recovery.Enabled {
			return -1, fmt.Errorf("recovery snapshots are turned off in the configuration (recovery.enabled), and every Git change needs one first, so %s was not run", p.GitOp.Name)
		}
		return -1, fmt.Errorf("recovery snapshots are off, so %s was not run", p.GitOp.Name)
	}
	sb, err := p.Backend.Start(ctx, launch)
	if brokerEnd != nil {
		// The sandbox holds its own copy now. Closing the supervisor's
		// makes the broker see the end of the sandbox as the end of the
		// control socket.
		brokerEnd.Close()
	}
	if err != nil {
		if errors.Is(err, backend.ErrNoDescriptorPassing) {
			return -1, fmt.Errorf("%w; on this backend every fetch and upload signs in on its own (D-079)", err)
		}
		return -1, err
	}
	started.Store(true)
	term.started()
	if op != nil {
		op.started()
	}
	cleanup.add("terminate sandbox", func() error {
		if cg != nil {
			if err := cg.Kill(); err != nil {
				log.Errorf("cgroup.kill: %v", err)
			}
		}
		return sb.Terminate()
	})
	if cg != nil {
		in, err := cg.Contains(sb.PID())
		if err != nil || !in {
			return -1, fmt.Errorf("resource limits: the sandbox did not start in its cgroup (%v)", err)
		}
	}
	// Runs first in cleanup (DESIGN §7 step 1); the later step above is
	// a no-op by then.
	if proxy != nil {
		cleanup.add("stop accepting egress connections", proxy.Close)
	}
	if gitBroker != nil {
		cleanup.add("stop accepting git broker connections", gitBroker.Close)
	}
	_ = m.To(Verifying, "")
	findings, err := sb.Verify()
	if ierr := interrupted(ctx); ierr != nil {
		return -1, ierr
	}
	if err != nil {
		fmt.Fprintf(p.Stderr, "gitbox: the sandbox did not pass verification; nothing was run.\n%s", backend.Describe(findings))
		if findings.Err() != nil {
			log.Debugf("%v", err)
			return -1, backend.ErrVerification // the report above has the details
		}
		return -1, err
	}
	log.Infof("sandbox verified: %d checks passed", len(findings))
	if err := sb.Proceed(); err != nil {
		return -1, err
	}
	_ = m.To(Running, "")
	if snap != nil && !p.helperOnly() {
		// The configuration's recovery.snapshot_interval (D-046, D-060).
		every := periodicSnapshotEvery
		if p.Config != nil {
			every = p.Config.Recovery.Interval()
		}
		// Added after "terminate sandbox", so it runs before it: a
		// snapshot in progress is stopped, not killed half-way.
		cleanup.add("stop periodic snapshots", snap.periodic(ctx, every))
	}
	if err := term.attach(sb, func(t *Terminated) { cancel(t) }); err != nil {
		return -1, err
	}
	// A courier lasts as long as the Trusted session that started it
	// (D-078) and is idle by design between operations.
	total, idle := time.Duration(lim.TimeoutMinutes)*time.Minute, time.Duration(lim.IdleTimeoutMinutes)*time.Minute
	if p.Courier != nil {
		total, idle = 0, 0
	}
	stopTimeouts := watchTimeouts(total, idle, term.activity(), func(t *Terminated) { cancel(t) })
	code, err = sb.Wait()
	stopTimeouts()
	term.detach()
	var t *Terminated
	if errors.As(context.Cause(ctx), &t) {
		log.Infof("session terminated: %s", t.Reason)
		fmt.Fprintf(p.Stderr, "gitbox: session terminated (%s)\n", textsafe.Line(t.Reason, 0))
		return t.Code, nil
	}
	log.Infof("command exited with status %d", code)
	if why := memoryNotice(cg, ident.LimitsBy == backend.LimitsByBackend, code, lim.MemoryMiB); why != "" {
		log.Infof("%s", why)
		fmt.Fprintln(p.Stderr, "gitbox: "+why)
	}
	if op != nil && err == nil {
		err = op.result()
	}
	return code, err
}

// memoryNotice says that the session ended because it reached its memory
// limit, or "" when it did not. With a session cgroup the kernel's own
// count tells. A container engine removes its cgroup with the container,
// so there the exit status is all there is, and the text only says what
// is likely.
func memoryNotice(cg *cgroup.Session, byEngine bool, code, mib int) string {
	const more = "Give it more with limits.memory_mib in the configuration, or run something that needs less."
	if cg != nil {
		if oom, err := cg.OutOfMemory(); err == nil && oom {
			return fmt.Sprintf("the sandbox used all the memory it may have (%d MiB), so the kernel ended it. Files in /workspace are kept. %s", mib, more)
		}
		return ""
	}
	if byEngine && mib > 0 && code == 128+int(syscall.SIGKILL) {
		return fmt.Sprintf("the command was killed (status 137). If nothing in the session did that itself, it most likely used all the memory it may have (%d MiB). %s", mib, more)
	}
	return ""
}

// sweepStale removes runtime directories left by crashed supervisors
// (DESIGN §7). Failures are logged; they do not affect this session.
func sweepStale(base string, removers map[string]backend.StaleRemover, out io.Writer, log *logx.Logger) {
	stale, err := SweepStale(base, removers)
	if err != nil {
		log.Errorf("stale session sweep: %v", err)
		return
	}
	for _, st := range stale {
		if st.Err != nil {
			log.Errorf("stale session %s (%s) not removed: %v", st.ID, st.Reason, st.Err)
		} else {
			log.Infof("removed stale session %s (%s)", st.ID, st.Reason)
		}
		if a := CrashAdvice(st, time.Now()); a != "" {
			fmt.Fprintln(out, "gitbox: "+a)
		}
		if a := TrustedAdvice(st); a != "" {
			fmt.Fprintln(out, "gitbox: "+a)
		}
	}
}

// SweepStale removes the runtime directories and cgroups of sessions
// whose supervisor no longer runs (also `gitbox --cleanup`).
func SweepStale(base string, removers map[string]backend.StaleRemover) ([]runtimedir.Stale, error) {
	// A container outlives a killed supervisor (D-034 k): remove it
	// before the runtime directory it has mounted, and keep the
	// directory, so the next sweep tries again, if it cannot be removed.
	found, err := runtimedir.Sweep(base, true)
	if err != nil {
		return nil, err
	}
	keep := map[string]error{}
	for _, st := range found {
		if st.Meta == nil {
			continue
		}
		r, ok := removers[st.Meta.Backend]
		if !ok {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		rerr := r.RemoveStale(ctx, st.ID)
		cancel()
		if rerr != nil {
			keep[st.ID] = fmt.Errorf("its %s sandbox: %w", st.Meta.Backend, rerr)
		}
	}
	stale, err := runtimedir.SweepUnless(base, false, keep)
	for i, st := range stale {
		if st.Meta == nil || st.Meta.Cgroup == "" {
			continue
		}
		if cerr := cgroup.RemoveStale(st.Meta.Cgroup, st.ID); cerr != nil {
			stale[i].Err = errors.Join(st.Err, fmt.Errorf("cgroup: %w", cerr))
		}
	}
	return stale, err
}

// interrupted returns the termination cause once the session's context
// has been cancelled.
func interrupted(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return context.Cause(ctx)
}

// steps is a LIFO list of cleanup actions. Every step runs even when an
// earlier one fails; failures are collected.
type steps struct {
	log  *logx.Logger
	list []step
	// Zero values select the cleanup* constants; tests set them.
	tries                  int
	pause, timeout, budget time.Duration
	// failed counts the steps that have failed or timed out so far in
	// run; a later step can read it.
	failed int
}

type step struct {
	name    string
	fn      func() error
	timeout time.Duration // 0: the steps' default
}

// skipped marks a cleanup step that could not apply; it is reported as
// SKIPPED, never as done, and does not fail the cleanup.
type skipped struct{ reason string }

func (s skipped) Error() string { return "skipped: " + s.reason }

func skip(reason string) error { return skipped{reason} }

func (s *steps) add(name string, fn func() error) { s.list = append(s.list, step{name: name, fn: fn}) }

// addWithin adds a step that may take longer than the default bound.
func (s *steps) addWithin(name string, timeout time.Duration, fn func() error) {
	s.list = append(s.list, step{name: name, fn: fn, timeout: timeout})
}

// Cleanup bounds (PLAN 9.3). A failed step is tried again, a few times
// with a short pause, because many failures are momentary (a process not
// yet reaped, a directory still busy). A step that does not return is
// abandoned after stepTimeout so the others still run.
const (
	cleanupTries       = 3
	cleanupPause       = 200 * time.Millisecond
	cleanupStepTimeout = 20 * time.Second
	cleanupBudget      = 60 * time.Second
)

// stepResult is one line of the cleanup report.
type stepResult struct {
	name  string
	state string // "done", "SKIPPED", "FAILED", "TIMED OUT"
	tries int
	err   error
}

// run runs every step, last added first, and returns one result per
// step. Every step runs even when an earlier one fails.
func (s *steps) run() ([]stepResult, error) {
	tries, pause, timeout, budget := s.tries, s.pause, s.timeout, s.budget
	if tries < 1 {
		tries = cleanupTries
	}
	if pause <= 0 {
		pause = cleanupPause
	}
	if timeout <= 0 {
		timeout = cleanupStepTimeout
	}
	if budget <= 0 {
		budget = cleanupBudget
	}
	deadline := time.Now().Add(budget)
	var errs []error
	var out []stepResult
	for i := len(s.list) - 1; i >= 0; i-- {
		st := s.list[i]
		r := stepResult{name: st.name}
		for {
			r.tries++
			within := timeout
			if st.timeout > 0 {
				within = st.timeout
			}
			err, ok := runBounded(st.fn, within)
			var sk skipped
			switch {
			case !ok:
				r.state, r.err = "TIMED OUT", fmt.Errorf("did not finish within %s", within)
			case errors.As(err, &sk):
				r.state, r.err = "SKIPPED", err
			case err != nil:
				r.state, r.err = "FAILED", err
			default:
				r.state, r.err = "done", nil
			}
			// A timed-out step may still be running; never start it twice.
			if r.state != "FAILED" || r.tries >= tries || time.Now().Add(pause).After(deadline) {
				break
			}
			s.log.Infof("cleanup: %s: %v; trying again", st.name, err)
			time.Sleep(pause)
		}
		switch r.state {
		case "SKIPPED":
			var sk skipped
			errors.As(r.err, &sk)
			s.log.Infof("cleanup: %s: SKIPPED (%s)", st.name, sk.reason)
		case "done":
			s.log.Debugf("cleanup: %s: done", st.name)
		default:
			s.log.Errorf("cleanup: %s: %s after %d tries: %v", st.name, r.state, r.tries, r.err)
			errs = append(errs, fmt.Errorf("%s: %w", st.name, r.err))
			s.failed++
		}
		out = append(out, r)
	}
	s.list = nil
	if len(errs) > 0 {
		return out, fmt.Errorf("%w: %w", ErrCleanup, errors.Join(errs...))
	}
	return out, nil
}

// runBounded runs fn and waits at most timeout for it. ok is false if it
// had not returned by then; it keeps running on its own.
func runBounded(fn func() error, timeout time.Duration) (err error, ok bool) {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case err := <-done:
		return err, true
	case <-t.C:
		return nil, false
	}
}

// TeardownReport is how one session's sandbox was taken apart.
type TeardownReport struct {
	// What names the session: a Git operation's name, "recovery upload"
	// or "session".
	What  string
	Ended time.Time
	// Steps are in the order they ran.
	Steps []CleanupStep
	// Destroyed: every step was done or skipped. Otherwise the session
	// ended NOT fully destroyed, as cleanupReport says.
	Destroyed bool
}

// CleanupStep is one cleanup step's result. State is "done", "SKIPPED"
// (it could not apply; never shown as done), "FAILED" or "TIMED OUT".
type CleanupStep struct {
	Name, State string
	Tries       int
	Err         string // why, for any state but done
}

func teardownReport(p Params, rs []stepResult, destroyed bool) TeardownReport {
	r := TeardownReport{What: "session", Ended: time.Now(), Destroyed: destroyed}
	switch {
	case p.GitOp != nil:
		r.What = p.GitOp.Name
	case p.Upload != nil:
		r.What = "recovery upload"
	}
	for _, s := range rs {
		c := CleanupStep{Name: s.name, State: s.state, Tries: s.tries}
		if s.err != nil && s.state != "done" {
			c.Err = s.err.Error()
			var sk skipped
			if errors.As(s.err, &sk) {
				c.Err = sk.reason
			}
		}
		r.Steps = append(r.Steps, c)
	}
	return r
}

// cleanupReport is what the user is shown when cleanup is incomplete:
// every step and its result, then what to do.
func cleanupReport(rs []stepResult) string {
	var b strings.Builder
	b.WriteString("gitbox: session NOT fully destroyed. Cleanup steps:\n")
	for _, r := range rs {
		line := fmt.Sprintf("  %-9s %s", r.state, r.name)
		if r.tries > 1 {
			line += fmt.Sprintf(" (%d tries)", r.tries)
		}
		if r.err != nil && r.state != "done" && r.state != "SKIPPED" {
			line += ": " + textsafe.Line(r.err.Error(), 200)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("Run 'gitbox --cleanup' to remove what is left; it is also swept at the next start.\n")
	return b.String()
}

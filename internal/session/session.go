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
	"io"
	"net/netip"
	"os"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/backend/container"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/gitprep"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
	"github.com/nishant-dd-24/gitbox/internal/verify"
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
	Bwrap       string // bubblewrap executable
	Self        string // gitbox executable bound into the sandbox
	Config      *config.Config
	Repo        string   // OWNER/REPO, or "" for the default workspace
	Command     []string // inside the sandbox; default: the login shell
	RuntimeBase string   // from runtimedir.Base
	Stdin       *os.File
	Stdout      *os.File
	Stderr      io.Writer // user-facing messages
	Log         *logx.Logger
	// Cgroups makes the session run under its own cgroup with the
	// configured memory, process and CPU limits. When set, failing to
	// create or verify the cgroup aborts the session.
	Cgroups bool
	// EgressResolve replaces the egress proxy's name resolver; nil uses
	// the system resolver. Only tests set it, to name hosts that resolve
	// to forbidden addresses.
	EgressResolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// SignIn replaces the device flow built from the configuration, and
	// GitHubURL the broker's upstream (default https://github.com). Only
	// tests set them, to use a fake GitHub.
	SignIn    *auth.Flow
	GitHubURL string
	// Container, when set, runs the session in a rootless Docker or
	// Podman container instead of bwrap; Bwrap and Cgroups are unused
	// (the engine applies the limits).
	Container *Container
}

// Container selects a container engine for a session.
type Container struct {
	Kind   string // container.Docker or container.Podman
	Engine string // engine binary
	Image  string // pinned by digest
	RootAs int    // Backend.RootAs
	// Limits are the limits the engine enforces; zero fields are not
	// requested (the profile allowed running without them).
	Limits config.Limits
	Run    container.Runner // nil: container.Exec
}

// ContainerShell is the login shell in a container session. The runtime
// image (contrib/container) provides it.
const ContainerShell = "/bin/bash"

// sandbox is what Run needs of a started sandbox, bwrap or container.
type sandbox interface {
	ptySource
	Verify() (verify.Findings, error)
	Proceed() error
	Wait() (int, error)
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
		if cerr := cleanup.run(); cerr != nil {
			_ = m.To(Failed, cerr.Error())
			fmt.Fprintf(p.Stderr, "gitbox: session NOT fully destroyed: %v\n", cerr)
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
	mgr, err := workspace.NewManager(p.Config.WorkspaceRoot)
	if err != nil {
		return -1, err
	}
	// The supervisor will hold a credential: keep other processes of this
	// user from reading its memory or dumping it (DESIGN §10).
	if err := setNonDumpable(); err != nil {
		return -1, err
	}
	var tok *auth.Token
	if wid.IsDefault() {
		_ = m.To(Authenticating, "skipped: default workspace has no repository")
	} else {
		_ = m.To(Authenticating, "")
		if tok, err = signIn(ctx, p.Config, p.SignIn, p.Stderr, log); err != nil {
			return -1, err
		}
		if tok != nil {
			cleanup.add("wipe GitHub credential", func() error { return wipeToken(tok) })
			cleanup.add("revoke GitHub credential", func() error {
				when := "when it expires"
				if !tok.Expires.IsZero() {
					when = "at " + tok.Expires.Format(expiryClock)
				}
				fmt.Fprintf(p.Stderr, "gitbox: GitHub credential wiped from memory; remote revocation SKIPPED (not available to a public client, D-012); it stops working %s.\n", when)
				return skip("not available to a public client (D-012)")
			})
		}
	}
	_ = m.To(Preparing, "")
	release, err := mgr.Lock(wid)
	if err != nil {
		return -1, err
	}
	cleanup.add("release workspace lock", func() error { release(); return nil })
	ws, err := mgr.Open(wid)
	if err != nil {
		return -1, err
	}
	log.Infof("workspace %s at %s (existing: %v)", wid, ws.Path, ws.Existed)

	sweepStale(p.RuntimeBase, log)
	rt, err := runtimedir.Create(p.RuntimeBase, id)
	if err != nil {
		return -1, fmt.Errorf("runtime directory: %w", err)
	}
	cleanup.add("remove runtime directory", rt.Remove)
	var cg *cgroup.Session
	if p.Cgroups {
		if cg, err = setupCgroup(id, p.Config.Limits, log); err != nil {
			return -1, fmt.Errorf("resource limits: %w", err)
		}
		cleanup.add("remove session cgroup", func() error { return removeCgroup(cg) })
	}
	backendName := "bwrap"
	if p.Container != nil {
		backendName = p.Container.Kind
	}
	meta, err := runtimedir.NewMeta(id, wid.String(), backendName)
	if cg != nil {
		meta.Cgroup = cg.Path
	}
	if err == nil {
		err = rt.WriteMeta(meta)
	}
	if err != nil {
		return -1, fmt.Errorf("session metadata: %w", err)
	}

	proxy, err := startEgress(p.Config.Network, rt.Join(egressSocket), p.EgressResolve, log)
	if err != nil {
		return -1, fmt.Errorf("egress proxy: %w", err)
	}
	cleanup.add("close egress proxy", proxy.Close)
	sockets := map[string]string{egressInside: rt.Join(egressSocket)}
	forward := []string{egressPort + "=" + egressInside}
	env := map[string]string{}
	for k, v := range proxyEnv {
		env[k] = v
	}
	var gitBroker *broker.Broker
	if !wid.IsDefault() {
		if gitBroker, err = startBroker(wid, tok, p.GitHubURL, rt.Join(gitSocket), p.Config, log); err != nil {
			return -1, fmt.Errorf("git broker: %w", err)
		}
		cleanup.add("stop git broker", gitBroker.Close)
		sockets[gitInside] = rt.Join(gitSocket)
		forward = append(forward, gitPort+"="+gitInside)
		for k, v := range gitEnv {
			env[k] = v
		}
	}

	insideBin := bwrap.InsideBinary
	shell := sandboxfs.ShellFor("/usr")
	uid, gid := os.Getuid(), os.Getgid()
	if c := p.Container; c != nil {
		insideBin, shell = container.InsideBinary, ContainerShell
		if c.RootAs >= 0 {
			// Rootless Docker: the session is uid 0 of the engine's user
			// namespace, which is the invoking user on the host.
			uid, gid = 0, 0
		}
	}
	etc, err := sandboxfs.WriteEtc(rt.Join("etc"), uid, gid, shell)
	if err != nil {
		return -1, err
	}
	cmd := p.Command
	if len(cmd) == 0 {
		cmd = []string{shell}
	}
	if !wid.IsDefault() {
		cmd = gitprep.Args(insideBin, remoteURL(wid), cmd)
	}
	term, err := newTerminal(p.Stdin, p.Stdout, p.Stderr)
	if err != nil {
		return -1, err
	}
	cleanup.add("restore host terminal", term.close)
	if err := interrupted(ctx); err != nil {
		return -1, err
	}
	lim := p.Config.Limits
	sio := term.configure()
	sandboxEnv := bwrap.SandboxEnv(id, shell, os.Getenv("TERM"), env)
	var sb sandbox
	if c := p.Container; c != nil {
		csb, err := container.Start(ctx, container.StartConfig{
			Engine: c.Engine, Run: c.Run, RunDir: rt.Path, Env: sandboxEnv,
			NoFile: uint64(lim.OpenFiles), PTY: sio.PTY, Forward: forward, RootAs: c.RootAs,
			Stdin: sio.Stdin, Stdout: sio.Stdout, Stderr: sio.Stderr,
			Spec: container.Spec{
				Kind: c.Kind, Image: c.Image, Name: "gitbox-" + id, Label: id,
				Self: p.Self, Workspace: ws.Path, Etc: etc,
				ExtraRO: p.Config.Toolchain.ExtraROPaths, Sockets: sockets,
				TmpfsBytes: int64(lim.TmpfsMiB) << 20, UID: os.Getuid(), GID: os.Getgid(),
				MemoryMiB: c.Limits.MemoryMiB, CPUs: c.Limits.CPUs, Pids: c.Limits.Pids,
				Command: cmd,
			},
		})
		if err != nil {
			return -1, err
		}
		term.started()
		cleanup.add("terminate sandbox", func() error {
			csb.Kill()
			return csb.VerifyGone(15 * time.Second)
		})
		sb = csb
	} else {
		spec := bwrap.Spec{
			Self:       p.Self,
			Workspace:  ws.Path,
			Etc:        etc,
			ExtraRO:    p.Config.Toolchain.ExtraROPaths,
			TmpfsBytes: int64(lim.TmpfsMiB) << 20,
			Env:        sandboxEnv,
			Sockets:    sockets,
			Command:    cmd,
		}
		sc := bwrap.StartConfig{
			Bwrap: p.Bwrap, Spec: spec, NoFile: uint64(lim.OpenFiles),
			Forward: forward,
			PTY:     sio.PTY, Stdin: sio.Stdin, Stdout: sio.Stdout, Stderr: sio.Stderr,
		}
		if cg != nil {
			sc.Cgroup = cg.Dir()
		}
		bsb, err := bwrap.Start(ctx, sc)
		if err != nil {
			return -1, err
		}
		term.started()
		cleanup.add("terminate sandbox", func() error {
			if cg != nil {
				if err := cg.Kill(); err != nil {
					log.Errorf("cgroup.kill: %v", err)
				}
			}
			bsb.Kill()
			return bsb.VerifyGone(5 * time.Second)
		})
		if cg != nil {
			in, err := cg.Contains(bsb.PID())
			if err != nil || !in {
				return -1, fmt.Errorf("resource limits: the sandbox did not start in its cgroup (%v)", err)
			}
		}
		sb = bsb
	}
	// Runs first in cleanup (DESIGN §7 step 1); the later step above is
	// a no-op by then.
	cleanup.add("stop accepting egress connections", proxy.Close)
	if gitBroker != nil {
		cleanup.add("stop accepting git broker connections", gitBroker.Close)
	}
	_ = m.To(Verifying, "")
	findings, err := sb.Verify()
	if ierr := interrupted(ctx); ierr != nil {
		return -1, ierr
	}
	if err != nil {
		fmt.Fprintf(p.Stderr, "gitbox: the sandbox did not pass verification; nothing was run.\n%s", bwrap.Describe(findings))
		return -1, err
	}
	log.Infof("sandbox verified: %d checks passed", len(findings))
	if err := sb.Proceed(); err != nil {
		return -1, err
	}
	_ = m.To(Running, "")
	if err := term.attach(sb, func(t *Terminated) { cancel(t) }); err != nil {
		return -1, err
	}
	stopTimeouts := watchTimeouts(time.Duration(lim.TimeoutMinutes)*time.Minute,
		time.Duration(lim.IdleTimeoutMinutes)*time.Minute, term.activity(), func(t *Terminated) { cancel(t) })
	code, err = sb.Wait()
	stopTimeouts()
	term.detach()
	var t *Terminated
	if errors.As(context.Cause(ctx), &t) {
		log.Infof("session terminated: %s", t.Reason)
		fmt.Fprintf(p.Stderr, "gitbox: session terminated (%s)\n", t.Reason)
		return t.Code, nil
	}
	log.Infof("command exited with status %d", code)
	return code, err
}

// sweepStale removes runtime directories left by crashed supervisors
// (DESIGN §7). Failures are logged; they do not affect this session.
func sweepStale(base string, log *logx.Logger) {
	stale, err := SweepStale(base)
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
	}
}

// SweepStale removes the runtime directories and cgroups of sessions
// whose supervisor no longer runs (also `gitbox --cleanup`).
func SweepStale(base string) ([]runtimedir.Stale, error) {
	stale, err := runtimedir.Sweep(base, false)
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
}

type step struct {
	name string
	fn   func() error
}

// skipped marks a cleanup step that could not apply; it is reported as
// SKIPPED, never as done, and does not fail the cleanup.
type skipped struct{ reason string }

func (s skipped) Error() string { return "skipped: " + s.reason }

func skip(reason string) error { return skipped{reason} }

func (s *steps) add(name string, fn func() error) { s.list = append(s.list, step{name, fn}) }

func (s *steps) run() error {
	var errs []error
	for i := len(s.list) - 1; i >= 0; i-- {
		st := s.list[i]
		err := st.fn()
		var sk skipped
		if errors.As(err, &sk) {
			s.log.Infof("cleanup: %s: SKIPPED (%s)", st.name, sk.reason)
			continue
		}
		if err != nil {
			s.log.Errorf("cleanup: %s: %v", st.name, err)
			errs = append(errs, fmt.Errorf("%s: %w", st.name, err))
		} else {
			s.log.Debugf("cleanup: %s: done", st.name)
		}
	}
	s.list = nil
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrCleanup, errors.Join(errs...))
	}
	return nil
}

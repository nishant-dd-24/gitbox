# Progress log

Build host: Ubuntu 24.04.5, kernel 6.18 x86_64, Go 1.27.5, bubblewrap 0.9.0 (not setuid). Tests run as unprivileged user `gbtest` where isolation is exercised.

Build-host limits (anything depending on them is marked UNVERIFIED):
- cgroup v2 is mounted in hybrid mode with only `hugetlb`; `memory`, `pids`, `cpu` are on cgroup v1. Real v2 limit enforcement cannot be exercised here.
- No systemd user session (`systemd-run --user` fails: no bus).
- No Docker daemon, no Podman.
- No registered GitHub App, so a real device flow cannot run.

## Phase 0 — done (2026-12-15)
- SRS saved verbatim; threat model, TDD, plan, decisions written.
- bwrap probe as `gbtest`: `--unshare-user --unshare-all --disable-userns --cap-drop ALL --new-session --size` all work; inside: CapEff/CapBnd 0, NoNewPrivs 1, only `lo`, `--size 1MiB` tmpfs stops writes at 1 MiB, nested `unshare -U` refused, `--info-fd` reports child pid and namespace inodes.
- Review: design covers every SRS §13 criterion; criteria 7 (limits) and 9 (real device flow) cannot be fully exercised on this host and will be marked UNVERIFIED.

## Phase 1 — done (2026-12-15)
Built: Go module (stdlib only), version stamping, `make check` gate; redacting logger; CLI parser; JSON config with validation; `strict`/`standard` profiles; runtime-dir selection; cgroup v2 discovery; host facts; backend interface and fail-closed selection (task 2.1 pulled forward); bwrap detection and probe sandbox; in-sandbox state collector and checks; `gitbox --check`.

Verified on build host as unprivileged `gbtest`: `gitbox --check` launches the probe sandbox and confirms, from inside, separate user/mnt/pid/net/ipc/uts namespaces, NoNewPrivs=1, empty capability sets, nested userns blocked (ENOSPC), 1 MiB tmpfs limit; runtime dir `/dev/shm/gitbox-<uid>` (no XDG_RUNTIME_DIR under `su`). Verdict correctly reports strict and standard as NOT SATISFIED because egress, pty, rlimit and cgroup enforcement are not implemented yet; exit code 1.

Review findings:
- `--verbose` and `--log-file` were parsed but not wired; wired to the session logger in Phase 3.
- `--check` runs the probe once per backend (cached); Select reuses the cache.
- Probe needs `gitbox` to be a static binary readable by the user; `make build` uses CGO_ENABLED=0. Documented requirement for packaging (Phase 11).
- Unit tests: cli, config, profile, backend selection, cgroup discovery (fake trees), runtimedir (real /dev/shm), verify (every violation has a negative case), logx.

## Phase 2 — done (2026-12-15)
Built: workspace manager (validation, ownership records, per-workspace flock, confirmed destroy); generated `/etc`; full bwrap argument builder; `__init` (RLIMIT_NOFILE, report on fd 3, waits for `G` on fd 4); host-side start/verify/proceed with bwrap `--info-fd` tie-in; process-gone verification (supervisor is a child subreaper); `session.Run` with LIFO, checked cleanup; `gitbox [OWNER/REPO]` behind the profile gate.

Verified on build host as `gbtest` (`make integration`, 8 tests):
- Verification passes 26 checks before the command runs: separate user/mnt/pid/net/ipc/uts/cgroup namespaces tied to bwrap's info, empty capability sets, NoNewPrivs, nested userns blocked, only `lo`, 2 visible pids, tmpfs sizes, RLIMIT_NOFILE soft = hard, every mount expected (bound host paths identified by device + path), descriptors exactly 0–4, environment allowlisted.
- Workspace writes persist across sessions; `/tmp` does not; runtime dir removed; nothing left in the runtime base; lock released; busy workspace refused.
- Background and `setsid` processes die with the sandbox; an unverified sandbox never runs its command.
- 34 escape probes blocked (host files, writes outside `/workspace`, remount, `/proc/sys`, user namespaces, su/setuid, host processes, internet TCP/UDP/DNS, host loopback TCP and abstract unix sockets, tmpfs overflow, raising RLIMIT_NOFILE, host env, extra fds); the same probes succeed on the host.
- `gitbox` refuses to start: strict/standard lack controlled-egress, fresh-pty, cgroup limits (correct for this build).

Found and fixed during the phase: bwrap `--dev` leaves an unbounded writable tmpfs at `/dev` → remounted ro; concurrent `Open`s could lose ownership records → state flock; bwrap's in-sandbox init can outlive the outer bwrap and be reaped late by the host init → subreaper + zombie-aware scan.

Review findings / open:
- Until the pty relay (Phase 3) the sandbox would get the host terminal as fds 0–2. `--new-session` already blocks TIOCSTI on it, but job control and Ctrl-C handling are wrong; this is why both profiles require `fresh-pty` and no session starts yet.
- Mount identity uses the filesystem `major:minor`; on btrfs subvolumes `stat` and mountinfo devices may differ, which would fail closed. UNVERIFIED (ext4 only here).
- Host terminal escape sequences from sandbox output are passed through (also after Phase 3); listed as residual risk in THREAT_MODEL.

## Phase 3 — done (2026-12-15)
Built: session state machine; terminal allocated by `__init` inside the sandbox's own devpts and handed to the supervisor over `SCM_RIGHTS`; supervisor relay with host raw mode, resize and mode restoration; non-interactive pass-through without any host terminal descriptor; signal and terminal-closure handling owned by `session.Run` (SIGHUP/SIGINT/SIGTERM/SIGQUIT and closure end the session with 128+signal; job-control signals and SIGPIPE caught and dropped); every descriptor above 2 close-on-exec before the command runs; `--log-file` sink (private file, debug level, redacted); `session.json` with supervisor PID and start time; stale-state sweep at session start and `gitbox --cleanup`; bwrap forked from a locked OS thread so PDEATHSIG fires only when the supervisor dies.

Verified on build host as `gbtest` (`make integration`, 15 tests, repeated runs stable):
- The command's terminal is `/dev/pts/0` of the sandbox's devpts, stdio are all on it, it is the session leader with that controlling terminal, only fds 0–2 are inherited, and its device/inode differs from the host terminal's.
- Window size follows the host terminal on start and on SIGWINCH; input reaches the command; ^C is delivered as SIGINT through the sandbox line discipline and does not end the session; exit status propagates.
- Host terminal is in raw mode while the session runs and its exact previous mode is restored afterwards.
- Closing the host terminal ends the session within milliseconds (status 129) with cleanup verified; SIGTERM to the supervisor ends it with 143 and cleanup verified.
- SIGKILL of the supervisor kills the foreground command, a background job and a `setsid` daemon in the sandbox within 5 s, releases the workspace lock, and `gitbox --cleanup` removes the leftover runtime directory; a live session's directory is never removed, and PID reuse is detected by start time.

Found and fixed during the phase: `TIOCSCTTY` failed with EPERM because `__init` is not the session leader under `bwrap --new-session` → `setsid` first; fd 5 (`/dev/null` in non-pty mode) leaked into the command → close-on-exec sweep in `__init`; a typed-ahead ^C flushes the pty input queue, so terminal tests drive the session by waiting for output.

Review against SRS §8:
- §8.2 triggers: shell exit, terminal closure, SIGHUP/SIGINT/SIGTERM, shell crash (exit status), backend failure (bwrap exit) all end the session through the same cleanup. SIGHUP and SIGINT use the same path as the tested SIGTERM; they are not sent separately in tests.
- §8.3 cleanup: steps 2–3 (terminate, verify) and 7–10 (tmpfs gone with the mount namespace, runtime directory with sockets and metadata removed and checked, no managed process left) are implemented and checked; steps 1 and 4–6 (stop broker, revocation, credential files) arrive with Phases 4–5. A failed step is reported as "session NOT fully destroyed" and the session exits non-zero.
- §8.4 abrupt termination: supervisor SIGKILL tested. Power loss and kernel shutdown leave only memory-backed runtime state (gone at reboot) and an flock (released by the kernel). Without cgroups (Phase 4) the guarantee rests on PDEATHSIG plus the PID namespace.

Open / UNVERIFIED:
- No end-to-end run of the `gitbox` CLI itself yet: the profile gate correctly refuses because controlled egress and cgroup limits are not implemented (Phase 4). The session code is exercised directly by the integration tests.
- A real terminal emulator closing (SIGHUP to the foreground job plus EIO) was simulated with a pty master close; the SIGHUP itself was not delivered in a test.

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
- `--verbose` and `--log-file` are parsed but not wired yet → wire in Phase 3 with the session logger.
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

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

## Phase 4 — done (2026-12-15)
Built: allowlisting `CONNECT` proxy on the host (exact or `*.suffix` names with ports, IP literals refused, every resolved address vetted and one forbidden answer refuses the name, the vetted address dialled, optional upstream proxy after vetting, header/dial limits, 64 tunnels, D-029); in-sandbox `__shim` forwarding `127.0.0.1:3128` to the proxy socket, with the proxy variables set and `NO_PROXY` for loopback; verification checks for routes and direct connections; cgroup v2 session cgroups (supervisor leaf, `memory.max`, `memory.swap.max=0`, `pids.max`, `cpu.max`, `memory.oom.group`, read back, bwrap started inside with `CLONE_INTO_CGROUP`, placement checked, `cgroup.kill` teardown, stale removal, D-030); CLI re-execution in a transient `systemd-run --user --scope` when the cgroup is not delegated (strict refuses without limits, standard runs and prints what is NOT ENFORCED); total and idle time limits ending the session with status 124.

Verified on build host:
- As `gbtest` (`make integration`, 17 tests pass, 2 skip): a sandboxed program sees only `lo` and no routes; direct TCP to public addresses fails; through the forwarder, names not on the allowlist, IP literals (public, loopback, private, IPv6 loopback) and plain HTTP are refused; an allowlisted name whose answer includes `127.0.0.1` is refused and the host listener it points at receives no connection; refusals are logged.
- Unit tests (with `-race`) for the proxy, shim, cgroup layer (fake kernel tree) and time-limit watch.
- As root against a real cgroup v2 directory (`GITBOX_TEST_CGROUP`, a test cgroup removed afterwards): `CLONE_INTO_CGROUP` placement, `cgroup.kill`, `cgroup.events`, stale removal refusing non-cgroup2 filesystems. No leftovers.
- First end-to-end runs of the `gitbox` CLI as `gbtest`: `--profile standard -- /bin/echo …` runs, prints the NOT ENFORCED line (no delegated cgroup here) and propagates exit status; the proxy variable is set inside; `--profile strict` refuses for missing cgroup limits.

UNVERIFIED on this host (written, run where the host allows):
- Memory, pids and CPU limits being enforced: the build host's cgroup v2 hierarchy has no memory/pids/cpu controllers (they are on v1) and there is no systemd user manager, so `TestMemoryLimitEnforced` and `TestPidsLimitEnforced` skip with that reason. Covered here by fake-tree unit tests and by the run-time read-back, which fails closed. The systemd scope re-execution is likewise not exercised.
- CPU limit has no behavioural test (only the written and read-back `cpu.max`).
- Time limits end-to-end: minute granularity makes an integration test slow; the watch is unit-tested and ends the session through the same cancellation path as the tested SIGTERM.
- Egress to an allowlisted name succeeding end to end: the build host reaches the internet only through its own agent proxy, which is the `upstream_proxy` case; tunnel success is covered by the proxy unit tests against a local server.

Review against SRS §6.4 and §6.7:
- §6.4: deny by default holds without the proxy (no interface but `lo`); host loopback, LAN, link-local and metadata addresses are unreachable directly and through the proxy; DNS is resolved only on the host and only for allowlisted names, so the sandbox cannot use DNS as a channel; programs that ignore the proxy variables fail closed. Residuals in THREAT_MODEL: an upstream proxy resolving differently from the host; data exfiltration to an allowlisted host (inherent to an allowlist).
- §6.7: limits fail closed when requested and not enforceable (strict), and standard says on one line which limits are missing. tmpfs sizes and `RLIMIT_NOFILE` were verified in Phase 2.

Gate for Phase 5: every Phase 2–4 security test that this host can run passes; the two resource tests skip for a host limitation, not a failure, and are recorded above. Proceeding to Phase 5. Acceptance criterion 7 (mandatory resource limits active) stays UNVERIFIED until the resource tests run on a host with a delegated cgroup v2 (systemd user session).

## Phase 5 — done (2026-12-15)
Built: device-flow client (`internal/auth`); token store in an `mlock`ed, non-dumped mapping outside the Go heap with checked wipe; non-dumpable supervisor; refresh tokens discarded (D-033); Git smart-HTTP broker restricted to the session's repository (`internal/broker`); `__gitprep` cloning or repointing `origin` inside the verified sandbox; session wiring with cleanup order broker → revocation (reported SKIPPED, D-012) → wipe; SKIPPED cleanup steps reported as such.

Verified on build host:
- Unit tests (with `-race`): device flow (pending, slow_down, expiry, denial, cancellation, malformed and hostile responses, verification address on another host, no redirects), secret store (wipe, never formatted or serialised), broker (only the four smart-HTTP requests for the one repository; traversal, other repositories, dumb protocol, wrong content types refused before reaching GitHub; sandbox `Authorization` and cookies replaced or dropped; 401 never passed on; redirects refused; pushes need a credential; wiped credential refused), `__gitprep` against `git http-backend`.
- As `gbtest` against a fake GitHub (device-flow endpoints plus `git http-backend`; `make integration`, 19 tests pass, 2 skip): sign in, clone a private repository, commit with a hook, push (the commit reaches the fake), other repositories refused through the broker; the credential is absent from every file under `/workspace`, `/tmp`, `/run`, `/etc`, `/home` and from every sandbox process's environment and command line (a planted control copy is found, so the search works), and absent from the sandbox output and the logs; cleanup wipes it and reports revocation SKIPPED. Without sign-in: public clone works, push refused, no credential sent. The SIGKILL test still takes the whole sandbox down with the broker in place.
- Against real GitHub as `gbtest` through the CLI (`--profile standard`, via the host's upstream proxy, no sign-in configured): `gitbox octocat/Hello-World` cloned through the broker, `git fetch` and `git pull` worked, a second session reused the workspace with `origin` repointed, and `git push` was refused with 403.

UNVERIFIED:
- Device flow and authenticated push against real GitHub: no client ID exists yet (D-011, open; Nishant to register a GitHub App). Covered by the fake GitHub only.
- `mlock` under a low `RLIMIT_MEMLOCK` (logged, not fatal) was not exercised; the build host allowed it.

Review against SRS §6.5, §6.6:
- §6.5: the token is in supervisor memory only; never in arguments, environment, shell history, Git configuration or a credential helper; the broker exposes only fetch and push for one repository and executes nothing; sandbox processes, hooks included, cannot retrieve it (tested). Code run by hooks, filters, helpers or signing programs runs in the sandbox and can at most push through the broker with the user's authority over that one repository (THREAT_MODEL residual).
- §6.6: device flow with the code shown and the phone instruction, cancellation, expiry and denial handled, responses never logged. Deviations recorded: remote revocation is not possible for a public client (D-012, reported SKIPPED); "minimum permissions" depends on the app Nishant registers: a GitHub App with per-repository access and expiring tokens is recommended (D-011); the default `repo` scope applies only to an OAuth App and is account-wide.
- Sign-in happens before the workspace lock is taken, so a busy workspace is refused only after signing in. Minor; noted for Phase 9 (failure handling).

## Phase 6 — done (2026-12-15)
Built: Docker and Podman backends driven through their CLIs (D-034). Rootless engines only, read from the engine; images pinned by digest and never pulled. `__init --control` connects to report, go-ahead and terminal sockets bound into the container; every connection is tied to the container by `SO_PEERCRED`, the container init's pid from `inspect` and the namespaces. Mount policy as strict as bwrap's plus what an OCI runtime adds. Limits read back from the host's cgroup files. `internal/nouserns` (since renamed `internal/sysfilter`) adds a seccomp filter that blocks user namespace creation, because Podman's default profile allows it. Container conformance tests and a CI job on rootless Podman 4.9.3 (ubuntu-24.04).

Verified in CI on real rootless Podman 4.9.3:
- `gitbox --check`: every Podman capability satisfied for strict and standard, including no-nested-userns (blocked by Gitbox's filter) and memory, swap, process and CPU limits applied by Podman and read back from the host.
- Session lifecycle: the command runs, its exit code comes back, the workspace persists, no container is left.
- Escape probes: 27 of 34 blocked; the other 7 are recorded container differences with reasons (read-only /sys and cgroupfs, the image's own /var and /home, the private /dev tmpfs, setuid binaries without capabilities, and pid 1 being the engine's init).
- The first real runs found four differences from the written policy, all refused as designed (fail closed) and then fixed: Podman rejects `uid=`/`gid=` tmpfs options; Podman adds its own read-only tmpfs mounts (now turned off); the read-only `/sys/dev/block` mask and `/run/.containerenv`; nested user namespaces allowed.

Verified in CI on a real host (bwrap backend): the memory and process limit tests pass under a delegated cgroup (systemd user scope). The memory test had a bug that would have made it fail on any host (it never allocated much); it now allocates 400 MB under a 64 MiB limit and the session is killed.

UNVERIFIED:
- Docker: no rootless Docker is available on the build host or in CI (the runner's Docker is rootful and is refused, as it should be). Docker-specific parts (uid 0 mapped to the user, the `/run` copy-up, the init path) are tested against fakes only.
- Docker and Podman on hosts with a hybrid cgroup layout.
- Known gap until Phase 9 (closed in 9.9): a container started for a supervisor that is killed kept running (D-034 k).

## Phase 7 — done (2026-12-15)
Built: the seccomp denylist (D-035), RLIMIT_CORE=0 (D-036), and its extension (D-038): personality changes, `modify_ldt`, `uselib`, `syslog`, the NUMA calls, `TIOCSTI`/`TIOCLINUX`, and socket families other than unix, IPv4, IPv6 and netlink are refused; `ptrace` and `process_vm_*` only with `--allow-debugging`, a per-session flag with no configuration key, announced at start and recorded in `session.json`. Every session calls every refused call with harmless arguments and requires the filter's answer to each, and compares the SHA-256 of the installed program with Gitbox's own.

Verified: on the bwrap backend locally and in CI (filter installed, every probe answered as expected, the hash matched, `--allow-debugging` sessions verified with the debugging filter); arm64 tables checked against the Go `syscall` package at build time, not run on arm64 hardware (UNVERIFIED there).
Also verified in CI on rootless Podman: the whole session conformance suite passes, including the terminal tests (a container's init starts as a process-group leader; it now joins its parent's group to take the terminal), the memory and process limit tests, `--allow-debugging`, and 27 escape probes blocked with 7 recorded exceptions. One test is skipped there with its reason: a container outlives a killed supervisor until the next start (D-034 k, Phase 9). The resource and escape probes now use only tools every image has (perl, sh) and fail when one is missing, instead of passing by accident.

Push policy (D-039): the broker reads each push's commands before forwarding and refuses deletions, tag changes, `refs/gitbox/` and other namespaces, and updates whose old value is stale, answering git itself so the push fails with a reason. One-use grants exist as an API; the screen that issues them comes with the UI phases. Verified with unit tests, fuzzing of both parsers (about 3.6 million inputs, no failure) and real git through the fake GitHub (allowed branch push and new tag; refused tag move, deletion, notes ref and `refs/gitbox/`, nothing reaching the fake repository). NOT enforced: a force push of a branch (non-fast-forward) still goes through; the test documents it.

GitHub App sign-in (D-040): a public repository's number is read before sign-in and the credential is asked for that repository only; after sign-in Gitbox asks GitHub what a GitHub App credential reaches and says so, with the time it stops working, and cleanup names where to withdraw the app's access. Verified against the fake GitHub (repository number sent for a public repository, not for a private one; the message names two repositories when the App is installed on two) and with unit tests of every lookup and check answer. UNVERIFIED against real GitHub until a GitHub App is registered (D-011). The OAuth App path is kept until Nishant confirms its removal; it is named as account-wide when used.

AppArmor (D-041): `gitbox --apparmor-profile` prints a profile that lets the resolved bwrap path alone create user namespaces, and refuses a path anyone but root could replace; `--check` and a failed session name the two commands an administrator runs. Verified in a CI job on Ubuntu 24.04 with `kernel.apparmor_restrict_unprivileged_userns` left at 1: `--check` refuses and names the fix, the printed profile loads with `apparmor_parser`, and then `--check` passes and the whole integration suite passes with the restriction still on. The runner ships no profile for bwrap (only `unprivileged_userns` and `lxc-usernsexec`), so the earlier claim that Ubuntu ships one was wrong and is gone.

Untrusted text (D-042): `internal/textsafe` shows control, bidirectional and invisible characters as escapes, replaces invalid UTF-8 and caps lengths. The logger, every message the CLI writes, `--check` findings, verification failures, session errors and the sign-in message go through it. Verified with a hostile-string corpus (screen clearing, window title, clipboard and hyperlink sequences, 8-bit and UTF-8 C1 controls, carriage return, backspace, newline injection, right-to-left override, isolates, zero-width characters, invalid UTF-8, NUL, 100 000 characters) fed through the logger, the findings writer and the CLI's message writer, and by fuzzing (1.3 million inputs). The interactive terminal and a command's own output stay unfiltered, as documented.

git inside the sandbox (D-043): the clone never fetches submodules, even with `submodule.recurse=true` in the user's configuration (unit test with a real submodule; the test fails if recursion is turned on). `git --version` is read inside the sandbox and a version below 2.50.1 gets a warning that names the CVEs. Nishant chose warn only, since Ubuntu 24.04's and Debian 13's default git are below the number but carry the fixes; nothing refuses.

Install scripts (D-044, PLAN 7.10): strict sessions turn package install scripts off through the environment, standard sessions leave them on, and `--install-scripts` / `--no-install-scripts` change that for one session. A unit test installs a local package with a postinstall script using the real npm 10.9, pnpm 10.28 and Yarn 1.22, with the project's `.npmrc` and `.yarnrc` turning scripts on: the script runs without the variables and does not run with them, for all three. An integration test checks the variables inside the sandbox and the notice. Yarn 2+ is UNVERIFIED; the variables can be unset by code in the sandbox, and other installers are not covered (THREAT_MODEL).

Limits on the host-side services (PLAN 7.3): a stdlib token bucket (`internal/ratelimit`) limits the broker to a burst of 60 requests and then 5 a second, refused with 429 before reaching GitHub, and the egress proxy to a burst of 100 new connections and then 20 a second, refused before any name is resolved. Egress tunnels that move nothing either way for 10 minutes are closed, and the broker's keep-alive connections after 60 s. Unit tests cover each (with `-race`). The numbers are first guesses; a very large `npm install` opening many connections at once has not been tried against them (UNVERIFIED), and a refusal says plainly what happened.

Host-side input review (PLAN 7.4, docs/PARSER_REVIEW.md): every place the host reads bytes chosen by the sandbox, GitHub or the host is listed with its bounds and tests. New fuzzers for the CONNECT parser and the broker's route parser found one thing: the egress port accepted `+443` and `0443` (right port, no bypass; now plain decimal only). Reading the code found a second: code in the sandbox could leave directories without permissions so that `gitbox --destroy` stopped half way; the removal now opens them up through `O_NOFOLLOW` descriptors and never follows a link (test fails without the fix as a normal user).

A second session for a repository already in use now stops before the user is asked to sign in (the workspace lock is taken first; integration test).

Open, with defaults built: D-040 (private repositories sign in without the repository limit, since GitHub hides them before sign-in), D-044 (install scripts belong to the profile). Not built, as Nishant chose for now: P-ADR-12 and 13.

## Phase 8 — done
`--backend auto` now says, when it succeeds after skipping a backend, which one it chose and why each earlier one was not used, at session start and in `--check` (unit test). Failure already listed every rejection.

When `$XDG_RUNTIME_DIR` is unset or unsafe, the runtime directory falls back to `/dev/shm/gitbox-<uid>`; a link or a directory others can reach there is refused, and the failure message now lists why each place was turned down (unit tests with a fake `/dev/shm`).

Before re-executing inside a systemd user scope, Gitbox now starts a throwaway scope around `true`. Where the user manager is missing or refuses, strict refuses with that reason and standard runs without limits and says so; before, systemd-run's own error ended the session even under standard (unit test; the refusal checked on this host, which has no user bus).

`gitbox --check` now has an upstream proxy line: the configured `network.upstream_proxy`, or, when none is set, a warning naming the proxy variable this shell sets and that Gitbox ignores (the value is never printed; it can hold a password). The upstream proxy itself was built in Phases 4 and 5 and is what this build host uses for every real GitHub test. Proxies that need a password stay unsupported.

Phase 8 is done.

## Phase 9 — in progress
Exit status is now stable and documented (D-050): Gitbox's own refusals and failures exit 125 instead of 1, 2 or 3, a missing command 127 and an unrunnable one 126 (from inside the sandbox, as a shell does), and `--check` keeps 1 for "cannot run here". Integration test for 126/127; unit test fixing the values.

If the egress proxy or the Git broker stops serving, or one of their handlers panics, the session now ends with 125 and names the component, instead of running on without network or Git access (before, the failure was only logged, and the broker's HTTP server would have kept serving after a panic). Unit tests for both components; an integration test makes the proxy's resolver panic mid-session and checks the command is stopped.

Cleanup now retries a failed step (3 tries, 200 ms apart), abandons a step that hangs for 20 s so the others still run, stops retrying after 60 s, and, when anything is left, prints every step with its result and tries and points to `gitbox --cleanup`. Unit tests cover a step that succeeds on the third try, one that always fails, one that hangs, a skipped one and the overall budget. Not tried against a real stuck kernel resource.

The recovery store exists (`internal/recovery`, D-021/D-046): content-addressed blobs, atomically committed manifests, private permissions, strict manifest checks, blobs verified on read, incomplete and corrupt snapshots listed as such, discard and garbage collection. Unit tests, also as the non-root user; nothing writes snapshots yet (9.6–9.8).

Snapshot capture on the host side (9.6, part): given a file list, Gitbox opens the workspace and each path component without following symbolic links, stores a link as a link, skips anything that is not a regular file, a directory or a link, skips files over 10 MiB and stops adding at 200 MiB, and flags likely secrets (`.env`, private keys, credential files) as sensitive. Unit tests plant links to outside files, a FIFO, a linked workspace and an oversized snapshot. The list comes from `gitbox __snaplist`, run in a second sandbox that sees the workspace read-only (Bubblewrap `--ro-bind`, container `:ro`, and verification refuses a writable one); it uses `git ls-files` with the repository's fsmonitor turned off (a unit test plants an fsmonitor command and checks it never runs), or walks the tree when there is no repository.

Every session whose sandbox started now ends with a recovery snapshot, taken after the sandbox is gone and before the workspace lock is released. Integration tests, as the non-root user on Bubblewrap: a repository session's new, changed and untracked files are kept with HEAD and the branch, ignored files are not, a link to `/etc/passwd` is kept as a link and never read, `.env` is flagged; the default workspace is walked and a FIFO there is reported as left out; a lister that fails is reported to the user and the session still exits 0 with cleanup verified. Periodic snapshots every 5 minutes while the command runs (best-effort), skipped when nothing changed; an integration test with a short period checks that only changes produce snapshots and that no end snapshot repeats the last periodic one. Power loss during a write is UNVERIFIED by test (the fsync and rename order is unit-tested only through the incomplete-snapshot listing). Each session now keeps a journal under `state/sessions/` with an exclusive lock: unit tests cover a clean end (journal removed), a killed supervisor (no end record, lock free: reported as interrupted with its snapshots), a dirty end, a record cut short and a flipped checksum bit, and a journal directory others can read; the SIGKILL conformance test now also finds the dead session in the journal. The cgroup variant is UNVERIFIED here (no delegated cgroup on the build machine; it runs where CI has one) and the container variant runs in CI only.

`gitbox recover` lists, shows, restores and discards snapshots (9.12). Restore uses only a snapshot whose every file matches its hash, writes into a new directory (never the workspace, never over an existing directory) and keeps links as links. Unit tests restore a snapshot with a link to `/etc/passwd` and check it is not followed, refuse a damaged blob and leave nothing behind, refuse an existing or empty destination, and check that discard does nothing without the typed id.

The next start of a workspace now keeps an interrupted session's work (9.11): before the new sandbox starts, it copies the workspace into a snapshot of the dead session, tells the user which snapshot holds it, and only then resolves the journal. The SIGKILL conformance test now starts a second supervisor and checks that a file the killed session wrote is in that snapshot and that the message comes before the command's output. The snapshot is marked best-effort because a container of a killed supervisor can still be running (D-034 k); that gap is open and belongs to the failure-case work.

The container gap D-034 k is closed: every start and `gitbox --cleanup` remove a dead session's containers, matched by name and Gitbox's label on the local engine, before its runtime directory, and keep the directory to try again when the engine cannot remove them. Unit tests use a fake engine (names that only start the same are left alone, a remote engine is never called, a failed removal is an error). The SIGKILL conformance test now also runs on container backends, where it checks that `--cleanup` removes the surviving container and its processes; it runs in CI on rootless Podman and is UNVERIFIED on this machine (no engine) and on Docker.

Failure cases (9.9), each an integration test that checks the work is kept: a normal exit; the terminal closing; SIGTERM; the sandbox's init killed from outside (the session exits 137, cleanup is verified and the end snapshot holds the file written before); the supervisor killed (the next start keeps the work, and a surviving container is removed); a push that GitHub refuses (the snapshot holds the unpushed change, and its base commit is not the one on GitHub). Power loss is UNVERIFIED: only records and snapshots cut short are tested.

Phase 10. `gitbox --panic` kills every running session at once and removes all runtime state, and keeps workspaces, recovery snapshots and journals. It signals a supervisor only through a pidfd after checking the start time and the owner (unit tests: a reused PID is left alone, a process already gone is fine). The integration test starts two real sessions on a runtime base of its own, stops both, and checks that the supervisors and sandboxed commands are gone, no runtime state is left, both workspaces still hold their files and both journals remain for the next start. On the way, a supervisor that has exited but not been collected by its parent now counts as dead, so its state is swept. Session and idle time limits were built with the lifecycle and are unit-tested.

## Phase 11 — done (release key and first tag pending, Nishant)
11.4. `gitbox --list` shows each workspace Gitbox created, when, whether a running session is using it (read from the live runtime metadata, so it never takes a lock), whether its directory has gone, and how many recovery snapshots it has. `gitbox --destroy OWNER/REPO` is now wired: it asks for the repository name, takes the workspace lock (so a running session's workspace is refused), deletes the directory, and keeps the recovery snapshots, saying how many and how to see them; journals of interrupted sessions of that workspace are closed, since their work went with it. The default workspace is not deleted this way. Unit tests cover the listing, a session in use, a wrong or missing confirmation, an unknown workspace and the snapshots surviving.

11.1 (D-051). `install.sh` downloads a release without signing in, checks an SSH signature on `SHA256SUMS` against the release key written in the script, then the archive's checksum, then that the binary reports the requested version, and installs to `~/.local/bin` without root. Tests (`internal/installer`) run the real script, with only the release location and key changed, against a local HTTPS release server: checksum-only install, the latest release from the API, refusals for root, a bad version, a missing release, a relative `--dir`, a changed archive, a doubled checksum line, a symlinked binary and a wrong version; and with a key: a missing signature, another key's signature, the wrong namespace, `--no-signature` refused, a valid signature, and a changed archive with a matching `SHA256SUMS`. The signature tests need `ssh-keygen`, which the build machine lacks, so they run in CI only. No release key exists yet: until Nishant makes one, the installer refuses without `--no-signature`.

11.2 (D-051). A `v*` tag makes CI build both archives with `scripts/build-release.sh`, write `SHA256SUMS`, record build provenance and create a draft release with `install.sh`; it never publishes and holds no key. `scripts/sign-release.sh` signs on the maintainer's machine after rebuilding the tag and comparing every file in every archive. Tests: two builds of the same version give identical `SHA256SUMS`; the archive holds exactly `gitbox`, `LICENSE` and `README.md`, owned by 0/0, and the binary reports the version; the signing script, against a stand-in for `gh`, refuses an install.sh with no key, a published release, an unknown tag, an archive that differs from the rebuild (even with a matching `SHA256SUMS`) and a file that does not match `SHA256SUMS`; with `ssh-keygen` (CI only) it refuses the wrong key and uploads a signature that verifies. UNVERIFIED until the first tag: the workflow itself (it runs only on a tag, and no tag has been pushed) and `gh` against a real draft. `docs/RELEASING.md` has the maintainer's steps.

11.3. `docs/USER-GUIDE.md`: first run, sign-in, what the sandbox allows, profiles and backends, workspaces, recovery and emergency stop, and troubleshooting for each line `gitbox --check` can fail, each fix taken from the message Gitbox itself prints. Phase 11 is done except the release key and the first tag, which are Nishant's steps.

## Phase 12 — done in the CLI (screens come with Phases 15 and 16)
12.6. The notice on open (9.11) and show, restore and discard (9.12) existed; `gitbox recover diff` adds the comparison: a snapshot against the workspace now, or against another snapshot, file by file and as a unified line diff of text files. Unit tests cover every kind of difference, a directory replaced by a link to the outside (reported, never followed), size limits, sensitive files hidden unless asked, escape sequences in file contents shown as text, and the line diff applied with GNU patch at several context sizes. The recovery screens come with the TUI and web UI. The output of `recover list` and `recover show` now keeps every name from the sandbox on one line (a newline in a file name could forge a line of the listing).

12.7 (D-052). `gitbox recover upload ID` creates `gitbox/recovery/<session>/<snapshot>` after the user reads the review and types the snapshot id. Verified: the host's blob, tree and commit ids match git's own (`internal/gitobj`, against `hash-object`, `write-tree` and `commit-tree`); planning leaves out sensitive files, names Git refuses and names with control characters, and plans the same commit every time; `__recoverpush` against a real remote creates exactly the planned commit with the right parent and files, passes `git fsck --strict`, recognises a second upload, refuses to move an existing branch and refuses a staged file that does not match the plan; the broker refuses a recovery branch without a grant and lets one granted creation through once; and an integration test runs a real upload session through the broker to the fake GitHub (as an unprivileged user, on Bubblewrap here and on rootless Podman in CI): the branch holds the planned commit, `main` does not move, no workspace or snapshot is made, a second upload reports it is already there, an existing branch is left alone, and a plain `git push` to a recovery branch from a session is refused. The review and the typed confirmation were also run by hand against a real snapshot. UNVERIFIED: an upload to github.com itself (no test repository with a credential here; the fake GitHub runs git's own server) and so GitHub's acceptance of the one-commit-deep fetch of the parent (there is a fallback to fetching the branches), and Docker (none on the build machine).

## Phase 13 — in progress
13.0–13.1 (D-053). Every Git operation runs in its own verified sandbox with no network, through `gitbox __gitop` and a JSON protocol the host parses strictly. Tests: the helper against real repositories (status with renames, untracked, non-ASCII names, conflicts and an empty repository; history with limits and revisions; branches with tracking; diffs of the working tree, the index and against a revision, binary files included); the host refuses 18 kinds of malformed or hostile answers and requests that could be read as options, pathspec magic or paths outside the project; an integration test (as an unprivileged user, Bubblewrap here, rootless Podman in CI) runs status in a real sandbox, checks that a reading operation takes no snapshot, that a writing one takes one first, and that an operation never makes a workspace.

13.2–13.3. `internal/app` holds status, history, branches, changes and the checkpoint, with failures in plain language; `gitbox git REPO status|log|branches|diff|save` shows them. The checkpoint shows the chosen files, their changes and a suggested description, asks, then records exactly those files after a recovery snapshot. Acceptance tests for the journeys "see what changed" and "save a checkpoint" (including a rename and the refusal during a conflict); the CLI asks before saving and saves nothing without a yes. Run by hand as an unprivileged user on a real workspace: status, branches, log, diff, a refused checkpoint with no identity (explained, files untouched), and a saved checkpoint with the user's global identity, each preceded by its snapshot.

13.4 (D-054). Upload and get latest reach GitHub only through the session's broker, each in its own sandbox with its own sign-in. Tests: the helper against bare repositories standing in for GitHub (a first upload creates and tracks the branch; an upload behind GitHub is refused and GitHub keeps its work; get latest fast-forwards the checked-out branch and moves another branch without touching files; it refuses when both sides moved, when unsaved changes would be overwritten, and for a branch never uploaded); requests and remotes that are not the broker's are refused; journeys for upload and get latest (plans, refusals, a stale plan still refused, the default workspace refused); the CLI asks before uploading and lists what arrived, escaped; an integration test (unprivileged user, real sandbox, fake GitHub through the broker with device sign-in) uploads, fetches, gets someone else's work and shows the broker still refusing a `gitbox/recovery/` branch. UNVERIFIED: against real GitHub (D-011).

## v0.1 acceptance (SRS §13), as of Phase 5
| # | Criterion | Status |
|---|-----------|--------|
| 1 | Installs without root | Static binary; installer is Phase 11. Runs as unprivileged `gbtest`. |
| 2 | Launches a Bubblewrap sandbox | Verified |
| 3 | No arbitrary host files | Verified (escape probes) |
| 4 | No host credentials | Verified (escape probes, credential search) |
| 5 | No unrelated host processes | Verified |
| 6 | Enforced network restrictions | Verified |
| 7 | Mandatory resource limits active | Verified in CI (bwrap under a delegated cgroup; Podman limits read back from the host); fail closed in strict |
| 8 | Repository writable and persistent | Verified |
| 9 | GitHub device authentication works | Verified against a fake GitHub; real GitHub UNVERIFIED until a client ID exists (D-011) |
| 10 | Raw credentials inaccessible to project processes | Verified |
| 11 | Normal Git operations through the broker | Verified (fake GitHub; real GitHub fetch/pull) |
| 12 | Closing the terminal ends the session | Verified |
| 13 | Temporary auth and filesystem state destroyed | Verified (wipe checked, runtime dir and tmpfs gone) |
| 14 | No managed child processes survive | Verified |
| 15 | Failed security checks prevent execution | Verified |
| 16 | No automatic fallback weakens security | Verified for strict (refuses); standard prints what is NOT ENFORCED |
| 17 | Conformance suite passes | Passes; in CI including the resource tests and rootless Podman |

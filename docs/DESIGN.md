# Gitbox technical design (TDD)

Status: Phase 0 deliverable; updated as phases land. Normative source: `SRS-v0.1.0.md`. Threats: `THREAT_MODEL.md`. Decisions: `DECISIONS.md`.

## 1. Process model

```
gitbox (supervisor, host, trusted)
 ├─ egress proxy        unix socket  <rt>/egress.sock   -> allowlisted host:443 only
 ├─ git broker          unix socket  <rt>/git.sock      -> https://github.com/<owner>/<repo>.git only
 ├─ pty master          relays host terminal <-> sandbox pty
 └─ bwrap  (in session cgroup, --die-with-parent)
     └─ bwrap init (PID 1 of sandbox PID ns)
         └─ gitbox-init (= /run/gitbox/gitbox __init, ro-bound)
             ├─ shim 127.0.0.1:3128 -> /run/gitbox/egress.sock
             ├─ shim 127.0.0.1:3129 -> /run/gitbox/git.sock
             └─ $SHELL (or `-- command`)          <- untrusted from here on
```

- `<rt>` is the session runtime directory, memory-backed, mode 0700 (§6).
- The same `gitbox` binary provides the supervisor and, via the hidden `__init` subcommand, the in-sandbox init. It is bound read-only into the sandbox, so no second artefact is shipped.
- Session ends when the shell exits, the host terminal hangs up, or the supervisor receives SIGHUP/SIGINT/SIGTERM/SIGQUIT. SIGINT from the keyboard reaches the sandbox through the pty, not the supervisor, while a shell is attached.

## 2. Package layout

| Package | Responsibility (SRS ref) |
|---------|--------------------------|
| `cmd/gitbox` | entry point; dispatch to CLI or `__init` |
| `internal/cli` | argument parsing, commands, output (4.2 A, 9) |
| `internal/config` | config file load/validate; refuses credential-like keys (9.3) |
| `internal/hostcheck` | host capability probes (3.2) |
| `internal/profile` | security profiles and requirement evaluation (6.1, 6.7) |
| `internal/backend` | `Backend` interface, capabilities, registry, selection (5.1, 5.5) |
| `internal/backend/bwrap` | Bubblewrap backend (5.2) |
| `internal/backend/container` | Docker and Podman backends (5.3, 5.4) |
| `internal/session` | state machine, supervisor, cleanup (4.2 B, 8) |
| `internal/pty` | pty allocation, raw mode, window size, descriptor passing |
| `internal/sandboxinit` | in-sandbox init: verifier, forwarder start, shell launch |
| `internal/shim` | in-sandbox loopback port forwarder to supervisor sockets (`__shim`) |
| `internal/verify` | mountinfo / status / namespace checks (4.2 G, 6.2) |
| `internal/egress` | allowlisting CONNECT proxy (6.4) |
| `internal/cgroup` | cgroup v2 delegation, limits, kill (6.7, 8.3) |
| `internal/runtimedir` | memory-backed session directory (8.4) |
| `internal/workspace` | repo ids, workspace paths, persistence (7) |
| `internal/auth` | device flow, in-memory token, broker (4.2 C/D, 6.5, 6.6) |
| `internal/logx` | redacting, ephemeral logger (11) |
| `internal/textsafe` | shows controls, bidirectional and invisible characters in untrusted text instead of passing them to the terminal; length caps (D-042) |
| `internal/apparmor` | the AppArmor profile for bwrap on hosts that restrict user namespaces (D-041) |

Dependencies: Go standard library only (D-002).

## 3. Backend interface

Adapted from SRS §5.1. Backends receive a fully resolved `SessionConfig` and never read CLI flags or global config.

```go
type Backend interface {
    Name() string
    Detect(ctx) error                                  // binary present, runtime usable
    Capabilities(ctx) (Capabilities, error)            // what it can actually enforce on this host
    Prepare(ctx, *SessionConfig) error                 // build args, generated files
    Start(ctx, *SessionConfig, IO) (Sandbox, error)    // launch, return handle
    Cleanup(ctx) error                                 // backend-specific teardown
}
type Sandbox interface {
    Verify(ctx) error        // host-side checks of the running sandbox
    Proceed() error          // release gitbox-init to start the shell
    Wait() (ExitStatus, error)
    Terminate(ctx) error     // kill tree, verify gone
}
```

`Verify`/`Terminate` live on the running handle because they need its PIDs; the SRS notes the API may evolve.

**Selection** (`backend.Select`): explicit name → that backend or error; `auto` → first of bwrap, podman, docker whose `Capabilities` satisfy every requirement of the active profile. Unsatisfied requirements are listed in the error. When `auto` succeeds after skipping a backend, the session start and `--check` say which backend was chosen and why each earlier one was not used (PLAN 8.1).

## 4. Security profiles

| Requirement | `strict` (default) | `standard` |
|-------------|--------------------|-----------|
| user, mount, pid, net, ipc, uts namespaces | required | required |
| no_new_privs, empty capability sets | required | required |
| nested userns disabled | required | required |
| controlled egress (proxy) | required | required |
| cgroup v2 memory, pids, cpu limits | **required** | applied if available; missing ones are printed as `NOT ENFORCED` at start |
| tmpfs size limits, RLIMIT_NOFILE | required | required |
| non-setuid bwrap | required | required |

`standard` exists because SRS §3.2 ties cgroups to "the strict resource-controlled profile". It must be selected explicitly (flag or config); it never activates by fallback.

## 5. Sandbox filesystem (Bubblewrap)

Root is a fresh tmpfs. Mounts, in order:

| Target | Source | Mode |
|--------|--------|------|
| `/usr` | host `/usr` | ro, nosuid, nodev |
| `/bin`, `/lib`, `/lib64`, `/sbin` | symlink into `/usr` on merged-usr hosts; ro-bind otherwise | ro |
| `/etc/passwd`, `/etc/group`, `/etc/hosts`, `/etc/resolv.conf`, `/etc/nsswitch.conf` | generated in `<rt>/etc` | ro |
| `/etc/ssl`, `/etc/ca-certificates`, `/etc/alternatives`, `/etc/ld.so.cache`, `/etc/localtime` | host, if present | ro |
| `/proc` | new procfs (inside PID ns) | rw by kernel rules |
| `/dev` | bwrap minimal /dev: null zero full random urandom tty bound from the host, new devpts; no `/dev/shm` | the `/dev` tmpfs itself is remounted ro right after creation (it has no size limit); device nodes and `/dev/pts` are separate rw mounts |
| `/tmp`, `/run`, `/home/gitbox` | tmpfs, size-limited | rw |
| `/proc/keys`, `/proc/key-users` | host `/dev/null`, on a mount without devices | cannot be opened (D-085 b) |
| `/run/gitbox` | tmpfs of 1 MiB | remounted ro after its binds (D-085 a) |
| `/run/gitbox/egress.sock`, `/run/gitbox/git.sock` | `<rt>` sockets | ro (connecting still works) |
| `/run/gitbox/gitbox` | the running gitbox executable | ro |
| `/` | sandbox root tmpfs | remounted ro after setup (`--remount-ro /`) |
| `/workspace` | validated workspace dir | rw |

bwrap reads these options from a descriptor, so host paths are on no command line (D-085 b). No other host path is reachable. `/etc/shadow`, host `$HOME`, `/run/user`, `/var` do not exist in the sandbox.

Environment is built from scratch: `PATH`, `HOME=/home/gitbox`, `USER=gitbox`, `LOGNAME`, `SHELL`, `TERM` (copied if it matches `^[a-zA-Z0-9._+-]+$`), `LANG=C.UTF-8`, `HTTPS_PROXY`/`https_proxy`/`HTTP_PROXY`/`http_proxy`/`ALL_PROXY=http://127.0.0.1:3128`, `NO_PROXY=127.0.0.1,localhost`, `GIT_CONFIG_NOSYSTEM=1`, `GITBOX_SESSION=<id>`.

The sandbox user keeps the caller's UID/GID (bwrap default) and is named `gitbox` in the generated passwd file.

## 6. Session runtime directory

`$XDG_RUNTIME_DIR/gitbox/<session-id>` if `$XDG_RUNTIME_DIR` is owned by the caller, mode 0700, and on tmpfs; else a `os.MkdirTemp` 0700 directory under `/dev/shm` (tmpfs check). If neither is memory-backed, startup fails. Contents: `etc/` (generated files), `egress.sock`, `git.sock`, `session.json` (pid, start time, backend, cgroup path — no secrets). Removed and verified gone during cleanup.

## 7. Lifecycle (SRS §8)

States: `INITIALIZING → PREFLIGHT → AUTHENTICATING → PREPARING → VERIFYING → RUNNING → TERMINATING → CLEANING → DESTROYED`, plus `FAILED`. Transitions are validated by `session.Machine`; any error before `RUNNING` jumps to `TERMINATING`.

Cleanup steps, each recorded with a result. A failed step is tried up to 3 times, 200 ms apart; a step that has not returned after 20 s is abandoned (never started twice) so the rest still run; retries stop once cleanup has taken 60 s, but every step runs at least once. If any step failed or timed out, Gitbox prints every step with its result and number of tries, points to `gitbox --cleanup`, and exits 125 (PLAN 9.3):

1. stop accepting broker/proxy connections (close listeners);
2. terminate sandbox: SIGKILL bwrap → kernel kills PID namespace; with cgroups also `cgroup.kill`;
3. verify: bwrap reaped; cgroup `cgroup.procs` empty (or, without cgroups, no process whose `/proc/<pid>/ns/pid` equals the sandbox PID namespace inode remains);
4. save a recovery snapshot (section 11a; a failure is reported and the step skipped, never a cleanup failure; bound 150 s);
5. stop broker; revocation request and check (D-084); wipe token bytes;
7–9. remove sockets, generated files, `session.json`, runtime dir; `rmdir` session cgroup;
10. re-verify nothing remains.

**Terminal (D-008)**. If stdin or stdout is a terminal, the session is interactive: after verification `__init` opens a pty in the sandbox's own devpts (`/dev/pts/0`), sends the master to the supervisor over fd 5 (`SCM_RIGHTS`), waits for the supervisor to set the window size from the host terminal (ack byte), calls `setsid` if needed, takes the slave as controlling terminal and `dup3`s it onto 0/1/2. Before `exec` it marks every descriptor above 2 close-on-exec. The supervisor puts the host terminal in raw mode (only when stdin is a terminal; refused from a background job), relays stdin→master and master→stdout, follows SIGWINCH, and restores the saved mode right after the sandbox exits and again in cleanup. Non-terminal stdin in an interactive session ends with `^D` on the sandbox terminal. Otherwise stdin and stdout (pipes or files) are passed to bwrap directly. bwrap's stderr is always a pipe copied to the user's stderr (CR inserted while raw). No host terminal descriptor reaches bwrap in either mode.

**Termination triggers (SRS §8.2)**. SIGHUP, SIGINT, SIGTERM, SIGQUIT and host-terminal closure (EOF/EIO on a terminal stdin, or a write error on stdout) cancel the session context; bwrap is killed and the session reports 128+signal (closure counts as SIGHUP, 129). Before RUNNING the same cancellation aborts the start. Signals are watched from the start of `session.Run` until cleanup has finished. SIGTSTP/SIGTTIN/SIGTTOU/SIGPIPE are caught and dropped; catching rather than ignoring keeps bwrap's default dispositions (ignored signals survive `exec`), and catching SIGPIPE stops a closed stdout from killing the supervisor before cleanup.

**Time limits (SRS §6.7)**. `limits.timeout_minutes` ends any session that long after its command starts; `limits.idle_timeout_minutes` ends an interactive session after that long with no terminal input or output (both relay directions count as activity; a non-interactive session has no idle limit because there is no terminal to watch). Either ends the session through the same cancellation path as a termination signal, with exit status 124 (as `timeout(1)`) and a message naming the limit. 0 disables a limit.

**Component failure (PLAN 9.2)**. The egress proxy and the Git broker run in the supervisor. If either stops serving other than by cleanup, or one of its handlers panics, the session ends through the same path as a termination signal, with status 125 and a message naming the component; neither is used again in an unknown state (net/http would otherwise recover the panic and keep serving).

**Exit status (D-050)**. The command's own status, or: 124 time limit; 125 Gitbox refused or failed (reason on standard error); 126 command not runnable; 127 command not found; 128+n ended by signal n. `--check`: 0 can run, 1 cannot, 125 the check failed.

**Abrupt termination**: `--die-with-parent` (PDEATHSIG) kills bwrap if the supervisor dies; PID-namespace teardown kills everything inside. Stale runtime dirs and cgroups from a crashed supervisor are swept on the next start and by `gitbox --cleanup`, after confirming the recorded supervisor PID/start-time no longer exists.

**Emergency stop (D-016; PLAN 10.1)**. `gitbox --panic` reads no configuration, so a broken file cannot stop it. For every runtime directory whose recorded supervisor still runs, it opens a pidfd for that PID, checks that the process has the recorded start time and belongs to the user, and sends SIGKILL through the pidfd, so a reused PID is never signalled; it then waits up to 5 s for each to be gone (a zombie counts as gone). There is no graceful cleanup and no snapshot: bwrap dies with its supervisor, and the sweep that follows (the same as `--cleanup`) kills what is left in each session cgroup, removes surviving containers and deletes every runtime directory. Workspaces, the recovery store and the session journals are kept, so the next start of each workspace keeps the interrupted work (11a). It exits 125 if any session or its state could not be removed, and says which.

## 8. Network (SRS §6.4)

- `--unshare-net`: only `lo`, no routes. This is the enforcement; the proxy is the only exit.
- Egress proxy (host): HTTP `CONNECT host:port` only; allowlist of exact hostnames or `*.suffix` with port (default port 443). Resolves via the host resolver, rejects any address in loopback, RFC 1918, link-local, CGNAT, ULA, multicast, unspecified, documentation and the host's own interface addresses (read again for every connection, so one taken during the session counts; unreadable: refused), then dials the vetted IP. IP-literal targets are rejected. Default allowlist is **empty**: GitHub traffic goes through the broker (D-009). Limits (PLAN 7.3): 64 open tunnels, 64 more connections that have not sent their request yet (a new one closes the oldest, D-085 c), a burst of 100 new connections and then 20 a second (more get 429 before anything is resolved or dialled), 8 KiB and 10 s for the CONNECT request, 15 s to resolve and connect, and a tunnel that moves no byte either way for 10 minutes is closed.
- DNS: generated `resolv.conf` has no nameserver; there is no route to any resolver.
- Verified before the shell starts: only `lo` present; no route through any other device (`/proc/net/route`, `/proc/net/ipv6_route`); direct TCP to four public addresses (IPv4 and IPv6) fails. The bound socket's identity is checked like every other bind.
- Port forwarder: after the go-ahead, `__init` starts `gitbox __shim` in its own session (so terminal signals never reach it) and waits until it listens on `127.0.0.1:3128` before running the command. It copies bytes to `/run/gitbox/egress.sock` and enforces nothing; killing it only removes the sandbox's own way out. It ends with the sandbox's PID namespace.
- Proxy details and limits: D-029.

## 9. Resources (SRS §6.7)

cgroup v2 only. Gitbox needs a delegated, caller-writable cgroup with `memory`, `pids`, `cpu` in `cgroup.controllers`. Discovery: `/proc/self/cgroup` `0::` path. If that cgroup is not writable or holds other processes, the CLI first checks that the user manager will start a delegated scope (it starts one around `true`; a missing bus or a refusal counts as no scope), then re-executes itself once as `systemd-run --user --scope --quiet --collect --unit=gitbox-<random> -p Delegate=yes -- gitbox <same arguments>` with `GITBOX_SCOPE=1` (transient, removed on exit; never enables units); if the scope still gives no delegated cgroup, strict refuses and standard runs without limits and prints which ones are NOT ENFORCED.

Session (`internal/cgroup`, D-030): the supervisor moves itself into `<base>/gitbox-supervisor` (a cgroup with processes cannot give controllers to its children), enables `+memory +pids +cpu` in `<base>/cgroup.subtree_control`, and creates `<base>/gitbox-<id>` with `memory.max`, `memory.swap.max=0` (if the file is missing, the session is refused when `/proc/swaps` lists any swap), `pids.max`, `cpu.max = <cpus×100000> 100000` and `memory.oom.group=1`. Every value is read back. bwrap is started directly inside it with `CLONE_INTO_CGROUP` (Go `SysProcAttr.UseCgroupFD`), and the supervisor checks `/proc/<bwrap>/cgroup` before verification, so no sandbox process ever runs outside the limits. The sandbox sees its cgroup as `/` (cgroup namespace) and has no cgroup filesystem mounted, so it cannot move itself or change its limits. Teardown writes `cgroup.kill` (falling back to SIGKILL per listed process), waits for `cgroup.events` `populated 0`, and removes the directory. `session.json` records the cgroup; the stale sweep empties and removes it after confirming the supervisor is gone, and only for a `gitbox-<id>` directory on a cgroup2 filesystem.

tmpfs sizes use bwrap `--size`. `RLIMIT_NOFILE` is set on the bwrap process.

System call filter (Phase 7, D-035, D-038): `__init` installs a seccomp denylist on every thread before anything is probed or run, in both backends. The verification calls every refused call with harmless arguments and requires the filter's answer to each, and requires the SHA-256 of the installed program to equal Gitbox's, so a weaker filter that happens to give the same answers is refused. `ptrace` and `process_vm_*` are refused unless the session is started with `--allow-debugging`.

## 10. Authentication (SRS §6.5, §6.6)

- **Sign-in** (`internal/auth`, state AUTHENTICATING, only when a repository is named). Device flow against `https://github.com/login/device/code` and `/login/oauth/access_token` with `auth.client_id` and `auth.scopes` from the configuration. The user sees only the verification address (which must be on GitHub's own host) and the user code, with the instruction to sign in on their phone. `interval`, `slow_down`, `expired_token`, `access_denied` and Ctrl-C (any termination trigger) are honoured. With no client ID configured (D-011 open) the session continues without a credential and says so: fetch of public repositories only.
- **Token store**. The access token goes straight from the response into a `Secret`: an anonymous mapping outside the Go heap, `mlock`ed, `MADV_DONTDUMP`, never formatted or serialised; the response body and the refresh token are zeroed (D-033). The supervisor sets `PR_SET_DUMPABLE=0` at session start. Cleanup stops the broker first, then asks GitHub to revoke the credential once (D-073 b, D-084) and reports what GitHub showed (confirmed only on a 401 afterwards), then wipes the mapping and checks it.
- **Broker** (`internal/broker`, THREAT_MODEL S12). Host side, unix socket `<rt>/git.sock` bound at `/run/gitbox/git.sock`, served in the sandbox on `127.0.0.1:3129` by `__shim`. It accepts only `GET /<owner>/<repo>.git/info/refs?service=git-upload-pack|git-receive-pack` and `POST /<owner>/<repo>.git/git-upload-pack|git-receive-pack` with the exact content type, for the session's repository (case-insensitive), and forwards them to `https://github.com/<owner>/<repo>.git/...` with `Authorization: Basic x-access-token:<token>` added on the host. From the sandbox it forwards only `Git-Protocol`, `Accept`, a `git/…` `User-Agent`, content type and encoding; the sandbox's own `Authorization` and cookies are dropped. Upstream 401/403/404 become 403 with a plain message (a 401 would make git prompt inside the sandbox), redirects are refused, only content-type and caching headers come back, and bodies are streamed. Pushing needs a credential. Limits: 256 MiB fetch request, 2 GiB push, 16 concurrent requests, a burst of 60 requests and then 5 a second (more get 429 with `Retry-After` and never reach GitHub, so a loop in the sandbox cannot spend the user's GitHub rate limit), 10 s to send headers, 60 s idle keep-alive.
- **Push policy** (`internal/broker/push.go`, D-039). The receive-pack advertisement is read whole (at most 64 MiB) and its refs recorded. A push's pkt-line commands (at most 1000, push certificates refused, compressed bodies refused) are read before anything is forwarded. Every command must be allowed or the whole push is refused: branches under `refs/heads/` may be created or updated, tags under `refs/tags/` only created; deletions, tag changes, `refs/gitbox/` and other namespaces are refused, and so is any update whose old value differs from what GitHub advertised in this session. A refused push is answered locally with `report-status` (`ng <ref> gitbox: <reason>`, side-band when asked), logged, and never reaches GitHub. `AddGrant` records a one-use exception for one ref and exact old/new values; a grant is used only if the whole push is allowed. A non-fast-forward branch update is **not** detected (that needs the objects; not designed yet).
- **Clone and reopen** (`__gitprep`, D-022). The sandbox's command is wrapped as `gitbox __gitprep http://127.0.0.1:3129/<owner>/<repo>.git -- <command>`. Inside the verified sandbox it clones into an empty workspace, or points an existing repository's `origin` at this session's broker; a workspace with files but no repository is left alone. A failed clone ends the session (status 125, D-050) before the command runs. Host `git` never touches the workspace. `GIT_TERMINAL_PROMPT=0` is set so git never asks for credentials.
- **What the credential reaches** (D-040, `internal/auth/repo.go`). Before sign-in, `GET https://api.github.com/repos/{owner}/{repo}` without a credential gives the repository's number, sent as `repository_id` with the token request; a private or missing repository (404) or GitHub's anonymous rate limit leaves the credential unlimited, and the reason is shown. A redirect (renamed repository) or any other failure ends the session. After sign-in, a GitHub App credential (`ghu_`) is sent once each to `GET /user/installations` and `GET /user/installations/{id}/repositories` (at most 100 installations and 1000 repositories each, or the check is reported as not done), and the message says what it reaches and when it expires. An OAuth App credential (`gho_`) is reported as account-wide. Cleanup names where to withdraw the app's access.
- Host-side clients (sign-in, broker) verify TLS, ignore the host's proxy variables, use `network.upstream_proxy` when set and follow no redirects (D-033).

## 11. Workspace (SRS §7)

Root default `~/gitbox/workspaces`; workspace `<root>/<repo>` (D-007). Identity `<owner>/<repo>` stored host-side in `~/gitbox/state/workspaces.json` (not mounted); a different owner for an existing name is a conflict. Validation: owner 1–39 characters, `^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$` (no leading, trailing or doubled hyphen); repo `^[A-Za-z0-9._-]{1,100}$` after stripping one `.git` suffix, not starting with `..`. A directory under the root that Gitbox did not record is never adopted. Each workspace has an `flock` in the state dir so two sessions never share one; it is taken before sign-in, so a second session for the same repository stops before asking the user to sign in. Path resolved with `EvalSymlinks`, must stay under the root, be a directory owned by the caller and not group/world writable. `gitbox --destroy OWNER/REPO` requires typing the repository name to confirm.

## 11a. Recovery store (D-021, D-046; PLAN 9.4–9.5)

`internal/recovery`, under `<state>/recovery/<workspace>/`, every directory 0700 and every file 0600, owned by the user, never mounted into a sandbox. File contents are stored once as `blobs/sha256/ab/<hash>` (temporary name, fsync, rename, fsync of the directory). A snapshot is `<session>/<snapshot>/manifest.json`: written into `<snapshot>.tmp/`, fsynced, renamed, parent fsynced; the rename is the commit point. The manifest lists each file's path, type (regular file or symbolic link, the target kept as data), permission bits, size and hash, plus the session, reason (session end, periodic, interrupted), consistency (complete when the sandbox could not change files, best-effort otherwise), base commit, files deliberately not captured and a tree digest. A path or link target that is not valid UTF-8, which Linux allows and a JSON string cannot hold, is written as `{"base64": "..."}`, so the digest covers and a restore recreates its exact bytes; the upload plan (D-052) does the same. Manifests are parsed strictly (unknown fields refused, 32 MiB, 200 000 entries, clean relative paths outside `.git`, no entry inside another, no device or set-id files, digest must match); blobs are checked against their hash on every read. A listing marks each snapshot ok, incomplete (the `.tmp` directory of an unfinished write) or corrupt; only verified snapshots are ever restored. Blobs no valid snapshot names are collected only under the workspace lock, so no session of that workspace is writing.

**Snapshot content (PLAN 9.6).** The host never runs git on a workspace: a repository the sandbox could write can make git run commands (fsmonitor, filters, hooks). The file list comes from a second sandbox started with the same contract as the session's but the workspace bound read-only (`--ro-bind`, or `:ro` for containers; verification requires the mount read-only), no sockets, no forwarded ports, no terminal, inside the session cgroup when there is one, and bounded to 60 s. Its command, `gitbox __snaplist`, runs `git -c core.fsmonitor=false -c core.untrackedCache=false ls-files -z --cached --others --exclude-standard` when `/workspace/.git` is a directory (so ignored files and git's own special-file exclusion apply), or walks the tree skipping every `.git` otherwise, and writes a NUL-separated list headed by the mode, `HEAD`'s commit and the branch. The host reads at most 64 MiB, refuses a list not exactly in that format, drops a branch name unsafe to display, and hands the paths to the capture, which checks each again: every path component is opened from a descriptor of the workspace with `O_NOFOLLOW`, a link is recorded as its target text, anything that is not a regular file or link is left out and reported, a file over 10 MiB is left out, copying stops at 200 MiB, and names like `.env`, private keys and credential files are flagged sensitive.

**When snapshots are taken (PLAN 9.7).** At the end of every session whose sandbox started, as a cleanup step after the sandbox is terminated and the terminal restored, and before the cgroup, the runtime directory and the workspace lock are released, so nothing can change the files (consistency `complete`). A snapshot whose tree digest equals the session's previous one, or that holds no file, is not written. If the store cannot be opened the session runs and the user is told snapshots are off; if a snapshot fails the user is told it was not saved. Either way the work itself stays in the workspace. While the command runs, a snapshot is also taken every 5 minutes (PLAN 9.8), marked `best-effort` because files can change while they are copied; failures are logged rather than printed, because the session may own the terminal. The periodic loop is stopped, and a snapshot in progress allowed to finish or abandoned, before the sandbox is terminated. Every snapshot is committed with the store's fsync-and-rename sequence, so a crash or power loss leaves either the whole snapshot or an incomplete one that is never used.

**Session journal (PLAN 9.10).** Each session appends to `<state>/sessions/<session>.journal` (directory 0700, file 0600, created exclusively, `O_NOFOLLOW`) and holds an exclusive `flock` on it for its whole life; the kernel releases the lock on any exit, SIGKILL and crashes included. Records: `session-start` (repository, boot id, supervisor pid), `snapshot-written` (snapshot id), `session-end` (`clean` or `dirty`, the latter when any cleanup step failed). Each record is a 4-byte length, a CRC-32C and a JSON payload (64 KiB at most, unknown fields refused), and every append is fsynced. A reader stops at the first record that is cut short or fails its checksum and keeps what came before (a crash during an append). The journal is ended as the last cleanup step before the workspace lock is released; a clean end removes it. A journal with no clean end whose lock can be taken belongs to an interrupted session; one whose lock is held belongs to a live one and is left alone. If the journal cannot be created the session still runs and the user is told an interruption would go unnoticed.

**Reconciliation (PLAN 9.11).** When a session starts and holds the workspace lock, after stale runtime directories and cgroups are swept and before its sandbox starts, it scans the journals for interrupted sessions of the same workspace. The newest one gets a snapshot of the workspace as it is now (reason interrupted, recorded under the old session's id), taken by the same read-only lister, unless the workspace matches that session's last snapshot. The copy is marked best-effort: the sweep removes a dead session's container first (D-034 k), but when the engine cannot remove it the container may still be running, so nothing proves the files were still. The user is told which session, when it started, whether the computer restarted since, and which snapshot holds its work, before the command runs. The journal is resolved only after that; if the snapshot fails, the journal stays and the next start tries again. Older interrupted sessions of the same workspace are logged and resolved, since the newest one's snapshot holds the same files.

**`gitbox recover` (PLAN 9.12).** Runs on the host only and never starts a sandbox. `list [OWNER/REPO|default]` shows every workspace's snapshots, newest first, with reason, consistency, file count and size, branch and base commit, and how many files are sensitive or were left out; an incomplete or corrupt snapshot is listed as such with the problem; interrupted sessions found in the journal are listed after them. `show ID` prints the manifest, every file with its mode, size and the sensitive flag, link targets as text, and the files left out with the reason. `restore ID [--to DIR]` refuses any snapshot that is not ok, verifies every blob against its hash before writing anything, writes into a new temporary directory next to the destination (directories 0700, files created exclusively without following links, mode limited to the permission bits, size checked, fsync) and renames it into place; the destination must not exist, so the workspace is never overwritten (default `~/gitbox/restored/<workspace>-<snapshot>`). A link is restored as a link with its recorded target and is never followed. `discard ID` asks the user to type the snapshot id (or `--yes`), removes the manifest and then, only if the workspace lock is free, removes file contents no valid snapshot names; with a session running they are removed by a later discard.

**`gitbox recover diff` (PLAN 12.6).** Read-only, host-side. `diff ID` compares each file of the snapshot with the workspace now: changed, missing, permission bits only, file against link, or unknown (with the reason, such as a directory replaced by a link). The workspace is read as capture reads it, one directory at a time with `O_NOFOLLOW`, so a link never leads outside it, and contents are hashed, not stored. Files created after the snapshot are not listed, because telling which of them Git keeps would need Git on the host (D-022). `--with ID2` compares two snapshots, including files added in the second. Text files up to 1 MiB on both sides get a unified line diff (`internal/textdiff`, checked against GNU patch), capped at 2,000 lines per file; contents of sensitive files are shown only with `--sensitive`. Every path and line printed passes `textsafe`.

**`gitbox recover upload` (PLAN 12.7, D-052).** The host plans the recovery commit: which files go (sensitive files and names Git refuses stay out), the tree, and a commit with a fixed identity and time whose id it computes (`internal/gitobj`). After the user has read the review and typed the snapshot id, the plan and its blobs are staged in the state directory and an upload session starts: sign-in and the broker as in any session, the staged directory bound read-only as `/workspace`, no journal, no snapshot, and `__recoverpush` as the only program. It rebuilds the commit with git in a fresh repository under `/tmp` (`GIT_CONFIG_NOSYSTEM`, `GIT_CONFIG_GLOBAL=/dev/null`, no hooks, no templates), checks each id against the plan, fetches the parent one commit deep and pushes the commit to its branch. The broker refuses every push to `refs/heads/gitbox/recovery/` unless it is the one creation the upload session granted. The exit status says what happened: 0 created, 3 already there with this commit, 4 there with something else (left as it is), 125 failed; the local snapshot is kept in every case.

## 12. Logging (SRS §11)

`logx` writes to stderr at `--verbose`; a session log file exists only with `--log-file` (explicit consent); it receives debug-level lines, is created 0600 and opened `O_APPEND|O_NOFOLLOW|O_NONBLOCK`, and an existing file must be a regular file owned by the user with no group/other permission bits. Every message passes a redactor that masks GitHub token patterns (`gh[pousr]_…`, `github_pat_…`), `Authorization:` values, and userinfo in URLs. Auth response bodies are never handed to the logger.

## 13. Kernel and host requirements

Linux ≥ 5.14 recommended (cgroup.kill, CLONE_INTO_CGROUP ≥ 5.7); actual support is probed, not inferred from version: unprivileged user namespaces (`unshare -U` probe via bwrap), Ubuntu AppArmor userns restriction (`kernel.apparmor_restrict_unprivileged_userns`), bwrap ≥ 0.8 for `--disable-userns`, not setuid; cgroup2 mounted with delegated controllers for `strict`.

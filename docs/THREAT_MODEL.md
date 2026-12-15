# Gitbox threat model

Status: Phase 0 deliverable. Applies to v0.1 (Bubblewrap backend). Scope follows SRS §2, §6, §15.

## 1. Assets

| ID | Asset | Required property |
|----|-------|-------------------|
| A1 | GitHub OAuth access token (and refresh token, if issued) | Confidentiality; never reachable from the sandbox; never persisted |
| A2 | Device-flow `device_code` | Confidentiality until exchanged (it can be polled for a token) |
| A3 | Host user files: `$HOME`, `~/.ssh`, `~/.gitconfig`, `~/.git-credentials`, keyrings, browser profiles, `~/.config/gh`, `~/.docker/config.json` | Not readable or writable from the sandbox |
| A4 | Host runtime sockets: `$XDG_RUNTIME_DIR` (D-Bus, ssh-agent, gpg-agent, Wayland/X11, Docker/Podman API, PipeWire) | Not reachable from the sandbox |
| A5 | Host processes | Not visible, not signalable, not ptrace-able from the sandbox |
| A6 | Host and LAN network services, including host loopback | Not reachable from the sandbox |
| A7 | Workspace contents | Integrity against other host paths; persistence across sessions |
| A8 | Host availability (memory, CPU, PIDs, disk) | Bounded consumption by the sandbox |
| A9 | The user's terminal | No input injection from the sandbox into the host terminal |

## 2. Actors

| ID | Actor | Trust |
|----|-------|-------|
| T1 | Code from the repository or its dependencies (build scripts, tests, git hooks, package install scripts, editor plugins) | **Untrusted.** Primary adversary. Runs with the user's UID inside the sandbox |
| T2 | The developer using Gitbox | Trusted for intent; may make mistakes (wrong path, wrong repo) |
| T3 | Other unprivileged users on a shared host | Untrusted; must not reach session state |
| T4 | Host administrator / root | Out of scope (SRS §2.3, §15). Can read everything |
| T5 | Network attacker between host and GitHub | Defeated by TLS with system CA store |
| T6 | Malicious release mirror / tampered download | Defeated by checksum + signature verification (Phase 7) |

## 3. Trust boundaries

```
+--------------------------- host user (UID u) ---------------------------+
|  gitbox supervisor (trusted, non-dumpable)                              |
|   - session manager, egress proxy, auth broker, cgroup owner, pty master|
|   - holds A1/A2 in process memory only                                  |
|                                                                         |
|   B1: namespace boundary (user/mnt/pid/net/ipc/uts/cgroup) + cgroup      |
|   +-------------------------- sandbox --------------------------------+ |
|   |  gitbox-init (trusted until it execs the shell; runs verifier)    | |
|   |  shell + T1 code (untrusted)                                      | |
|   |  only channels out: pty slave, 2 unix sockets (egress, git broker)| |
|   +-------------------------------------------------------------------+ |
+-------------------------------------------------------------------------+
        B2: TLS to github.com / allowlisted registries (host side only)
```

- **B1** is enforced by the kernel (namespaces, cgroups, no_new_privs, empty capability sets). Bubblewrap only configures it; Gitbox verifies it from both sides (§5).
- The two unix sockets are the only sandbox-to-host data channels besides the pty. Each speaks one narrow protocol and is treated as attacker-controlled input by the supervisor.
- `gitbox-init` is trusted only until it starts the user shell. Everything after that point is T1.

## 4. Threats and mitigations

STRIDE-style, keyed to SRS §12.3 adversarial cases.

| # | Threat | Mitigation | Test |
|---|--------|-----------|------|
| S1 | Read `/etc/shadow`, host `$HOME`, `~/.ssh`, git credentials | Sandbox root is a fresh tmpfs; only `/usr` (ro), generated `/etc` files (ro), selected non-secret `/etc` entries (ro), `/workspace` (rw) are mounted. Host `$HOME` is never bound. Verifier rejects any mount outside the allowed set | `conformance: fs-*` |
| S2 | Reach host runtime sockets (ssh-agent, D-Bus, Docker API) | `$XDG_RUNTIME_DIR`, `/run`, `/var/run` are not bound; `/run` is a fresh tmpfs; env cleared so `SSH_AUTH_SOCK` etc. are absent; abstract unix sockets are isolated by the network namespace | `conformance: sock-*`, `env-*` |
| S3 | Enumerate/signal/ptrace host processes | Separate PID namespace; separate user namespace; `/proc` mounted fresh inside the PID namespace | `conformance: proc-*` |
| S4 | Inject keystrokes into the host terminal (TIOCSTI) | Sandbox never receives the host tty. Supervisor allocates a new pty and relays bytes; `--new-session` | `conformance: tty-*` |
| S5 | Privilege escalation via setuid binaries or file caps | `no_new_privs`; capability bounding set emptied (`--cap-drop ALL`); `/usr` mounted `nosuid` by bwrap; user namespace maps only the caller's UID | `conformance: priv-*` |
| S6 | Nested user namespaces to regain capabilities and attack kernel surface | `--disable-userns` (bwrap ≥ 0.8) | `conformance: priv-userns` |
| S7 | Network exfiltration / reaching LAN or host loopback | Network namespace with only `lo`; no route out. The only egress is the egress socket, served by a host-side CONNECT proxy that enforces a hostname:port allowlist, resolves names itself, rejects loopback/private/link-local/CGNAT/ULA/multicast results, and dials the vetted IP (no DNS rebinding) | `conformance: net-*`, `egress` unit tests |
| S8 | DNS bypass / DNS tunnelling | No resolver reachable inside the sandbox (no route, generated `/etc/resolv.conf` has no nameserver). Name resolution happens only in the proxy, only for allowlisted names | `conformance: net-dns` |
| S9 | Memory/PID/CPU exhaustion of the host | cgroup v2 `memory.max`, `pids.max`, `cpu.max`; tmpfs `size=`; `RLIMIT_NOFILE`. Strict profile refuses to start without them. The host-side broker and egress proxy are rate-limited, cap concurrent connections and close idle tunnels (PLAN 7.3) | `conformance: res-*`, `ratelimit`, broker and egress unit tests (UNVERIFIED where host lacks cgroup v2 controllers) |
| S10 | Surviving session end (daemonize, double-fork, `setsid`) | All sandbox processes live in one PID namespace whose init is bwrap; when it exits the kernel kills the namespace. `--die-with-parent` ties bwrap to the supervisor. With cgroups: `cgroup.kill` and an emptiness check. Cleanup is verified, not assumed | `conformance: life-*` |
| S11 | Read broker token from files, env, args, memory | Token held only in supervisor heap ([]byte, wiped on cleanup); never written to disk, env or argv; supervisor sets `PR_SET_DUMPABLE=0`; supervisor is outside the sandbox PID and user namespaces, so `/proc/<pid>/mem` is unreachable | `conformance: cred-*`, `auth` unit tests |
| S12 | Abuse the broker as a general credential oracle | Broker is a git smart-HTTP reverse proxy, not a credential helper. It accepts only `GET /<owner>/<repo>.git/info/refs?service=git-{upload,receive}-pack` and `POST /<owner>/<repo>.git/git-{upload,receive}-pack` for the session's authorised repository, forwards bodies to `https://github.com`, and injects `Authorization` on the host side. It never returns credentials and executes nothing. Pushes are checked by ref before anything is sent (D-039): branches may be created and updated, tags only created; deleting a ref, changing a tag, writing `refs/gitbox/` or any other namespace, and an update whose old value is not what GitHub advertised in this session are refused with a `report-status` answer and never forwarded. One-use grants from Gitbox's own interface can allow one listed exception | `broker` unit and fuzz tests, `integration: TestPushPolicyThroughBroker` |
| S13 | Malicious git hooks / filters / `core.sshCommand` / `credential.helper` / signing programs | These run inside the sandbox, which never holds the token. Worst case they act on the workspace or push through the broker (same authority as the user, limited to that one repo) | `conformance: git-hooks` |
| S14 | Workspace path traversal / mounting arbitrary host paths | Repo identifiers validated against GitHub's character set; workspace path built from validated components under the configured root, `filepath.Clean`, symlink-resolved and re-checked to stay under the root, owned by the caller, not group/world writable | `workspace` unit tests |
| S15 | Logs leak secrets | Single redacting logger; tokens never passed to it; auth response bodies never logged; logs go to stderr / session tmpfs only unless the user opts in | `logx` unit tests |
| S16 | Silent security downgrade | Profiles declare required capabilities; selection refuses any backend that cannot meet all of them; explicit backend choice is never substituted | `backend` selection tests |
| S17 | Tampered release | Release checksums + signature verification in bootstrap (Phase 7) | `install.sh` tests |
| S18 | Other host users reach session state | Runtime dir under `$XDG_RUNTIME_DIR` (0700) or a 0700 directory on `/dev/shm`; sockets inside it; filesystem type verified to be tmpfs/ramfs | `runtimedir` tests |

## 5. Verification strategy (SRS §4.2 G, §6.2)

Verification inspects actual state, never the requested configuration:

1. **Inside, before untrusted code** (`gitbox-init`): parses `/proc/self/mountinfo`; checks every mount point is in the allowed set and that `/workspace` is the only writable non-tmpfs mount; `/proc/self/status` shows `CapEff=0`, `CapBnd=0`, `NoNewPrivs=1`; only `lo` exists; no inherited fds beyond the control pipes; environment equals the generated allowlist; PID namespace contains only expected processes; a direct TCP connect to a public IP fails.
2. **Outside** (supervisor): reads `/proc/<child>/ns/*` and asserts every namespace inode differs from the supervisor's; checks the child is in the session cgroup with the configured limits (strict profile).
3. Only when both pass does the supervisor send the `proceed` byte; `gitbox-init` then closes the control pipes and starts the shell. Any failure aborts and triggers cleanup (SRS §8.1).

## 6. Residual risks and documented limitations (SRS §8.4, §15)

- **Kernel**: a kernel bug in namespaces, cgroups or any reachable syscall breaks B1. Since Phase 7 a seccomp denylist (D-035) removes the kernel interfaces with the worst record that a development sandbox does not need (keyrings, BPF, perf events, userfaultfd, io_uring, module and kexec loading, the mount API, file handles); D-038 adds personality changes, `modify_ldt`, `uselib`, `syslog`, the NUMA calls, terminal input injection (`TIOCSTI`, `TIOCLINUX`), socket families other than unix, IPv4, IPv6 and netlink, and `ptrace` and `process_vm_*` unless a session is started with `--allow-debugging`; everything else stays reachable, so kernel bugs in allowed syscalls remain a residual risk.
- **Root / admin**: can read supervisor memory, attach debuggers, read workspaces. Out of scope.
- **Swap / hibernation / crash dumps**: the token lives in its own `mlock`ed mapping excluded from core dumps (D-033), and the supervisor is non-dumpable. Copies outside Gitbox's control remain in the Go heap and TLS buffers while requests are made (the `Authorization` header string built per broker request); the kernel may write those to swap or a hibernation image. If `RLIMIT_MEMLOCK` prevents locking, the mapping itself is swappable; this is logged.
- **SSD remanence / backups**: workspace data is ordinary files; no secure deletion.
- **Host keyloggers, screen capture**: the device code and terminal I/O pass through the host.
- **Allowed egress is an exfiltration path**: anything reachable through the allowlist (a package registry, GitHub via the broker for that repo) can receive data the sandbox can read, i.e. the workspace. The allowlist limits destinations, not data.
- **Package install scripts** (D-044): in the strict profile the session sets `npm_config_ignore_scripts=true`, `YARN_IGNORE_SCRIPTS=true` and `YARN_ENABLE_SCRIPTS=false`, which npm 10, pnpm 10 and Yarn 1 obey even when the project's `.npmrc` or `.yarnrc` turns scripts on (unit test with real package managers). Yarn 2+ is UNVERIFIED. Code already running in the sandbox can unset the variables, and other installers (pip building a source package, cargo build scripts, `go generate`, `make`) run code regardless. This lowers the chance that installing a dependency runs its code; it does not stop code the user runs.
- **Token breadth**: a GitHub App credential is limited to the session's repository only when GitHub shows that repository before sign-in (public repositories); otherwise it reaches every repository the user installed the App on, and an OAuth App credential reaches every repository the account can reach. The user is told which, from GitHub's own answer (D-040). The broker uses the credential for one repository only, but a copy taken from the supervisor's memory is not so limited.
- **Token authority**: a pushed commit through the broker has the user's authority over the authorised repository. The push policy (D-039) refuses deletions, tag changes, other namespaces and stale updates, but it does **not** detect a non-fast-forward (force) push of a branch: checking ancestry needs the objects, and that is not designed yet. Branch protection on GitHub is the control for that.
- **Revocation**: GitHub's token-revocation API requires the OAuth app's client secret, which a public device-flow client must not embed. Gitbox therefore cannot revoke remotely; it relies on short-lived tokens (GitHub App user tokens expire after 8 hours) and wipes its copy. See DECISIONS D-012.
- **Bubblewrap installed setuid**: older distributions ship setuid bwrap. Gitbox refuses a setuid bwrap in every profile because its security model differs.
- **Terminal escape sequences**: sandbox output reaches the user's terminal emulator through the pty relay unfiltered. A hostile program can change the window title, colours or clipboard (OSC 52, where the emulator allows it) or exploit emulator bugs. Input injection (TIOCSTI) is blocked. The relay is not filtered, nor is a non-interactive command's own output: that is the program's output, as with any terminal program. Everything Gitbox itself shows (its messages, logs, `--check` findings, verification details, errors that quote the sandbox, the engine or GitHub) goes through `internal/textsafe` (D-042): controls and bidirectional characters are shown as escapes, invalid UTF-8 is replaced, lengths are capped, and continuation lines in logs are indented so none can pose as an entry.
- **Upstream proxy resolution**: with `network.upstream_proxy` set, the host vets the name's addresses but the upstream proxy resolves it again and may reach a different address (D-029). Only allowlisted names are ever sent upstream.

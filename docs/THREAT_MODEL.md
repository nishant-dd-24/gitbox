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
| S14 | Workspace path traversal / mounting arbitrary host paths | Repo identifiers validated against GitHub's character set; workspace path built from validated components under the configured root, `filepath.Clean`, symlink-resolved and re-checked to stay under the root, owned by the caller, not group/world writable, and no directory above it open to others (D-085 e) | `workspace` unit tests |
| S15 | Logs leak secrets | Single redacting logger; tokens never passed to it; auth response bodies never logged; logs go to stderr / session tmpfs only unless the user opts in | `logx` unit tests |
| S16 | Silent security downgrade | Profiles declare required capabilities; selection refuses any backend that cannot meet all of them; explicit backend choice is never substituted | `backend` selection tests |
| S17 | Tampered release | Release checksums + signature verification in bootstrap (Phase 7), on Windows too (D-086 v) | `install.sh` and `install.ps1` tests |
| S18 | Other host users reach session state | Runtime dir under `$XDG_RUNTIME_DIR` (0700) or a 0700 directory on `/dev/shm`; sockets inside it; filesystem type verified to be tmpfs/ramfs | `runtimedir` tests |

## 5. Verification strategy (SRS §4.2 G, §6.2)

Verification inspects actual state, never the requested configuration:

1. **Inside, before untrusted code** (`gitbox-init`): parses `/proc/self/mountinfo`; checks every mount point is in the allowed set and that `/workspace` is the only writable non-tmpfs mount; `/proc/self/status` shows `CapEff=0`, `CapBnd=0`, `NoNewPrivs=1`; only `lo` exists; no inherited fds beyond the control pipes; environment equals the generated allowlist; PID namespace contains only expected processes; a direct TCP connect to a public IP fails.
2. **Outside** (supervisor): reads `/proc/<child>/ns/*` and asserts every namespace inode differs from the supervisor's; checks the child is in the session cgroup with the configured limits (strict profile).
3. Only when both pass does the supervisor send the `proceed` byte; `gitbox-init` then closes the control pipes and starts the shell. Any failure aborts and triggers cleanup (SRS §8.1).

## 6. Residual risks and documented limitations (SRS §8.4, §15)

- **Kernel**: a kernel bug in namespaces, cgroups or any reachable syscall breaks B1. Since Phase 7 a seccomp denylist (D-035) removes the kernel interfaces with the worst record that a development sandbox does not need (keyrings, BPF, perf events, userfaultfd, io_uring, module and kexec loading, the mount API, file handles); D-038 adds personality changes, `modify_ldt`, `uselib`, `syslog`, the NUMA calls, terminal input injection (`TIOCSTI`, `TIOCLINUX`), socket families other than unix, IPv4, IPv6 and netlink, and `ptrace` and `process_vm_*` unless a session is started with `--allow-debugging`; everything else stays reachable, so kernel bugs in allowed syscalls remain a residual risk.
- **Names of host paths**: `/proc/self/mountinfo` in the sandbox shows where each bind mount comes from, such as the path of the workspace (and so usually the user's name) and of the gitbox executable; the kernel gives an unprivileged program no way to hide it. The options on bwrap's command line and the kernel keyrings listed in `/proc/keys` are hidden (D-085). In a container the engine decides: `/proc/keys` is covered, `/proc/key-users` (counts only) is not.
- **Root / admin**: can read supervisor memory, attach debuggers, read workspaces. Out of scope.
- **Swap / hibernation / crash dumps**: the token lives in its own `mlock`ed mapping excluded from core dumps (D-033), and the supervisor is non-dumpable. Copies outside Gitbox's control remain in the Go heap and TLS buffers while requests are made (the `Authorization` header string built per broker request); the kernel may write those to swap or a hibernation image. If `RLIMIT_MEMLOCK` prevents locking, the mapping itself is swappable; this is logged.
- **SSD remanence / backups**: workspace data is ordinary files; no secure deletion.
- **Host keyloggers, screen capture**: the device code and terminal I/O pass through the host.
- **Allowed egress is an exfiltration path**: anything reachable through the allowlist (a package registry, GitHub via the broker for that repo) can receive data the sandbox can read, i.e. the workspace. The allowlist limits destinations, not data.
- **Package install scripts** (D-044): in the strict profile the session sets `npm_config_ignore_scripts=true`, `YARN_IGNORE_SCRIPTS=true` and `YARN_ENABLE_SCRIPTS=false`, which npm 10, pnpm 10 and Yarn 1 obey even when the project's `.npmrc` or `.yarnrc` turns scripts on (unit test with real package managers). Yarn 2+ is UNVERIFIED. Code already running in the sandbox can unset the variables, and other installers (pip building a source package, cargo build scripts, `go generate`, `make`) run code regardless. This lowers the chance that installing a dependency runs its code; it does not stop code the user runs.
- **Token breadth**: a GitHub App credential is limited to the session's repository only when GitHub shows that repository before sign-in (public repositories); otherwise it reaches every repository the user installed the App on, and an OAuth App credential reaches every repository the account can reach. The user is told which, from GitHub's own answer (D-040). The broker uses the credential for one repository only, but a copy taken from the supervisor's memory is not so limited.
- **Token authority**: a pushed commit through the broker has the user's authority over the authorised repository. The push policy (D-039) refuses deletions, tag changes, other namespaces and stale updates, but it does **not** detect a non-fast-forward (force) push of a branch: checking ancestry needs the objects, and that is not designed yet. Branch protection on GitHub is the control for that. GitHub Free enforces it on public repositories only: in a private one of a free account nothing stops a force push.
- **Revocation**: cleanup asks GitHub to revoke the credential through `POST /credentials/revoke`, which needs no client secret, and reports it as confirmed only when GitHub refuses the credential afterwards (D-084). GitHub may only queue the request, may refuse it (rate limit, 60 an hour per address) or be unreachable; Gitbox then says so and when the credential stops working. A killed supervisor sends nothing: the credential is wiped from memory with the process and stays valid at GitHub until it expires (8 hours for a GitHub App user token; never for an OAuth App token, which the user withdraws in GitHub's settings), and the next start says so. With a GitHub App, revoking one credential ends all of the user's sign-ins to the app, also those of sessions on other computers (D-084 f). Verified against github.com with a GitHub App, on Linux and Windows; with an OAuth App it is UNVERIFIED.
- **Bubblewrap installed setuid**: older distributions ship setuid bwrap. Gitbox refuses a setuid bwrap in every profile because its security model differs.
- **Terminal escape sequences**: sandbox output reaches the user's terminal emulator through the pty relay unfiltered. A hostile program can change the window title, colours or clipboard (OSC 52, where the emulator allows it) or exploit emulator bugs. Input injection (TIOCSTI) is blocked. The relay is not filtered, nor is a non-interactive command's own output: that is the program's output, as with any terminal program. Everything Gitbox itself shows (its messages, logs, `--check` findings, verification details, errors that quote the sandbox, the engine or GitHub) goes through `internal/textsafe` (D-042): controls and bidirectional characters are shown as escapes, invalid UTF-8 is replaced, lengths are capped, and continuation lines in logs are indented so none can pose as an entry.
- **Upstream proxy resolution**: with `network.upstream_proxy` set, the host vets the name's addresses but the upstream proxy resolves it again and may reach a different address (D-029). Only allowlisted names are ever sent upstream.

## 7. Trusted Mode (D-071 to D-084)

Trusted Mode (`--mode trusted PATH`) gives up the sandbox around the
repository on purpose: the user's editor, terminal and tools work on a
repository on the host, and Gitbox handles Git, recovery and sign-in. The
design is in [TRUSTED-MODE.md](TRUSTED-MODE.md).

**Changes to the actors.** T1 (repository code) now runs outside any
sandbox whenever the user runs it, with the user's full authority. Gitbox
does not and cannot contain it. A new actor matters:

| ID | Actor | Trust |
|---|---|---|
| T4 | Programs the repository makes Git run: hooks, filters, `core.fsmonitor`, `credential.helper`, `core.sshCommand`, `ext::` and other transports, `include.path` | Untrusted for the credential. They run in Gitbox's local steps, as they would for the user's own Git |

**What is claimed.**

- The credential is never in a process that runs repository-controlled
  configuration. Local steps hold no credential. The network step runs in
  the same verified sandbox as Isolated Mode, on a transfer repository
  whose configuration Gitbox writes, with the native object store bound
  read-only and nothing else from the host: no `~/.gitconfig`, no home,
  no inherited environment. This does not depend on a list of dangerous
  configuration keys being complete. Tested with a hostile repository in
  both sign-in policies (TRUSTED-MODE §9).
- The credential is in no process's arguments or environment, is never
  written to disk or logs, and lives in the supervisor's locked,
  undumpable region, as in Isolated Mode.
- The broker is reached only by the network sandbox: by a descriptor
  passed into the long-lived courier (bwrap, one sign-in per session), or
  by a socket that exists only while one step runs (every-operation, and
  always on Podman and Docker).
- A reviewed plan is refused if the repository's state changed after the
  review. Git's own lock files are never removed or waited out.
- Gitbox never signals a process it did not start, never changes the
  user's Git configuration or credential stores, and never writes into the
  repository except through a reviewed operation. Restore writes into a
  new directory.

**What is not claimed.**

- Protection from a hostile process running as the same user. It cannot
  read the supervisor's memory (non-dumpable, F8), but it can use the
  user's own credentials, editor and terminal, and with the every-operation
  policy it can find the broker's socket while a step runs and push within
  the push policy (D-039). Same-user isolation needs Isolated Mode.
- That a change made between Gitbox's check and Git's own work is seen:
  the fingerprint narrows that window, it does not close it.
- Confinement of anything the repository runs in a local step: hooks and
  filters run as the user, as they would with `git` itself.
- That the credential is withdrawn after a crash or power loss (see
  Revocation above).

## 8. Managed Mode on Windows (D-086)

Managed Mode is for students who share a PC, and mostly also one Windows
account, and work in Visual Studio. Like Trusted Mode it has no sandbox:
the project's code, Visual Studio and its extensions run as the user. The
design, the experiments and a table of who reaches what are in
[WINDOWS.md](WINDOWS.md) (§5, §6.1, §8).

**What it is for.** Two things that go wrong on lab PCs without any
attacker: work is lost, and a sign-in is left behind for the next person.

**Changes to the actors.** On a shared account the next student is not
another user to Windows. They can read and change every file that Gitbox
leaves there. What they can do while Gitbox runs is what any process of the
user can do.

**What is claimed.**

- The credential is only in the memory of a courier process, in an
  AppContainer that other processes of the user cannot open for reading. It
  is not on the disk, in the Windows Credential Manager, in an environment
  or in arguments. No Git process holds it. Signing in happens on the
  student's phone, so the PC's browser is not signed in either.
- The courier does what is on its list and nothing else: sign in and out,
  and transfer for one repository, with the push policy (D-039) applied
  inside it. For backups it may change only the signed-in account's own
  backup branches.
- When somebody signs in before they choose a project (section 8.1), the
  courier transfers nothing until one is chosen, and then for that one only.
- The page can have Gitbox open these things: the project's folder, one of its
  solutions in Visual Studio, Windows' window for choosing a folder, and three
  pages of GitHub's: the sign-in, a new project, and letting the app in. It
  sends the wish and the number of a solution in a list that Gitbox made. No
  path, address or program name from the page reaches a command line (D-088 b,
  D-089).
- A folder that a student puts on GitHub is only read. Gitbox copies it, and
  does not follow links out of it (D-089 b).
- While somebody is signed in, Gitbox asks GitHub for news of that one project
  by itself, at least every five minutes, and fetches what is new into its
  history. Files are not changed by that. With nobody signed in it asks nothing
  (D-088 h).
- It signs out by itself when Windows locks, sleeps, signs out or shuts
  down, and after a time without input on the whole PC, and asks GitHub to
  revoke the credential each time.
- Git runs with a configuration that Gitbox writes. The project's hooks do
  not run, and repositories that need submodules, LFS or filters are
  refused.
- No pull, switch, undo or removal over work that is only in Visual
  Studio's memory, or through a link that stands where a folder should be.
- Installed by an administrator, the program and its settings cannot be
  changed by those who use the PC. Settings beside the program count only in
  that case.

**What is not claimed.**

- Protection from a hostile process of the same user. It can read and
  change the project, its history and the recovery copies, record the
  screen and the keyboard, and change how Gitbox is started, for example
  with a shortcut to another program. It can then show a sign-in code of its
  own. An earlier student can leave such a program behind. Against that help
  only separate Windows accounts, or PCs that are reset after each user. An
  administrator's installation closes one of these ways: replacing Gitbox.
- That the next person cannot see a project. It stays readable until it is
  removed from the PC, and deleted files can be recovered with the usual
  tools.
- That a backup is private. Everyone who can read the repository can read
  it, unsaved typing included. The student is told before they sign in.
  Files that look like secrets are left out by name and content, which
  misses some.
- That the credential is withdrawn when Gitbox is killed or the power
  fails: it is gone from the PC, and GitHub accepts it until it expires,
  8 hours with a GitHub App.
- That nothing is lost while nobody is signed in, or without a network:
  then there are only the copies on this PC.

**Verified against github.com itself** (24 Dec, PLAN 19.20), with a public
and a private repository: the sign-in, that GitHub refuses the credential
after each end of a session, the author's noreply address, and what the backup
branch holds and when it goes. Without a sign-in GitHub shows nothing of the
private repository.

**Not verified yet:** sleep on PCs with Modern Standby.

### 8.1 A sign-in before a project is chosen (S-02, D-088 c)

On Gitbox's first page a student can sign in, see the names of their projects
and choose one. Before, the courier knew its one repository from its first
moment. This is what changed.

**What the sign-in reaches in between.** At GitHub, everything that the app and
the account reach together: with a GitHub App, the repositories whose owners
allowed the app; with an OAuth app, all of the account's. Through the courier
only this: the list of the repositories, a look whether GitHub shows one that was
typed, the sign-out, and the choice. The list has each repository's name and
whether GitHub gives its size as 0, and whether the app may use all of the
account's repositories (D-089 g). None of that decides what is transferred. It refuses every request of Git's,
so whoever takes over the rest of Gitbox at that moment can read names, and
choose, but transfer nothing without a choice.

**The choice is made once.** The courier takes a repository's name one time and
keeps it until it ends, also over a sign-out. A second one is refused, and so is
another list. A courier that was started for a project takes no other from the
beginning. When GitHub does not show the project that was typed, nothing is
chosen, so that a typing mistake does not cost a second sign-in. When a chosen
project was not opened because the student stopped it, the next one needs a new
sign-in, and the page says why.

**If nothing is chosen.** The first page signs out as a session does: when
Windows locks, sleeps, signs out or shuts down, when nobody has touched the PC
for 15 minutes, with the button "Sign out", and when Gitbox ends. GitHub is asked
to revoke the credential each time.

**What got weaker.** For a public repository GitHub itself used to limit the
credential to that one, because Gitbox could name it before the sign-in (D-040).
After a sign-in on the first page only the courier limits it, as has always been
so for private ones. A credential that leaked out of the courier's memory would
then reach every repository where the app is allowed. Nothing else holds it, so
this needs a fault in the courier or in Windows' protection of it, or an
administrator. `gitbox OWNER/REPO` still names the repository first.

**Names on a shared screen.** The list shows the names of private projects to
whoever looks at the screen. It is there only while somebody is signed in, and is
neither stored nor logged.

### 8.2 A folder of the student's goes to GitHub (D-089)

**The window for the folder.** Windows loads extensions of other programs into
it, such as those of cloud storage. It therefore runs in a process of its own,
which holds no connection to the courier and answers with one path. An extension
there can do what any program of the user can do, and can answer with another
folder. The student sees the path on the page before anything is copied.

**What reaches GitHub.** The student sees how many files go, and by name what
stays behind. Secrets are recognised by the names of files only. A password
inside another file, such as a connection string in `Web.config`, goes to GitHub
with it, and the page does not say so. The project's own `.gitignore` can let
through what the page said stays here. The first version leaves it out all the
same, and later ones do not. The new project is private if the student leaves GitHub's
page as it was filled in. Gitbox does not check that.

**The wrong project.** Gitbox goes on by itself only with a new project of the
signed-in account under the proposed name, if it is empty or the only new one.
In every other case the student chooses. It copies nothing into a project that
has files.

**What stays on the PC.** Two copies of the project, the old folder and the new
one, for whoever sits there next. Removing the project from the PC removes the
new one only.

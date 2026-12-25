# Gitbox

[![CI](https://github.com/nishant-dd-24/gitbox/actions/workflows/ci.yml/badge.svg)](https://github.com/nishant-dd-24/gitbox/actions/workflows/ci.yml)

Go 1.26 or later. Linux x86_64 and Windows 11. MIT licence. Pre-release.

Gitbox opens a disposable, isolated shell for one GitHub repository on a
Linux machine you do not fully trust, or whose code you do not trust.
The repository's code runs in a rootless sandbox. There are no SSH keys and
no long-lived tokens on the host. When the terminal closes, everything
except the repository checkout is destroyed.

```sh
gitbox octocat/Hello-World     # sandboxed shell in a persistent workspace for that repo
gitbox                         # sandboxed shell in the "default" workspace
gitbox --check                 # what this host can enforce; starts nothing
gitbox --mode trusted ~/src/app  # Trusted Mode: a repository you already have, with your own editor
```

> **Pre-release.** Phases 0 to 18 are built and tested, and most of phase
> 19 (Windows); there is no tagged release yet. Read [Status](#status)
> before relying on it.

**On Windows 11** Gitbox does something else, in a mode of its own: it lets
students who share a PC work on a GitHub project in Visual Studio without
losing work or leaving a sign-in behind. There is no sandbox. See the
[Windows guide](docs/WINDOWS-GUIDE.md) and
[what it does not protect against](docs/THREAT_MODEL.md#8-managed-mode-on-windows-d-086).
The rest of this page is about Linux.

## How it works

The default mode on Linux. The repository's code reaches the outside only
through two Unix sockets and its terminal, and starts only after the
sandbox has been checked.

```mermaid
flowchart LR
    subgraph host["Host: Gitbox supervisor"]
        sup["Session manager<br/>starts, checks and ends the sandbox"]
        broker["Git broker<br/>holds the GitHub token in memory"]
        proxy["Egress proxy<br/>allowlist, no private addresses"]
    end
    subgraph box["Sandbox: Bubblewrap namespaces, seccomp filter, cgroup v2 limits (strict profile)"]
        init["Gitbox init<br/>reports what it can see"]
        shell["Shell and repository code<br/>read-only root, size-limited tmpfs"]
        ws[("/workspace<br/>writable and persistent")]
    end
    sup -->|"starts"| init
    init -->|"report"| sup
    sup -->|"go ahead, if every check passes"| init
    init --> shell
    shell --- ws
    shell -->|"Git, without a token"| broker
    shell -->|"other traffic"| proxy
    broker -->|"token added, this repository only"| github["GitHub"]
    proxy --> hosts["Allowlisted hosts"]
```

- **Sandbox.** Each session runs in [Bubblewrap](https://github.com/containers/bubblewrap)
  with its own user, mount, PID, network, IPC, UTS and cgroup namespaces, no
  capabilities, `no_new_privs`, no nested user namespaces, a read-only root
  and size-limited tmpfs. Only the workspace is writable and persistent.
- **Verify before run.** A small init inside the sandbox reports what it
  can see (namespaces, mounts, capabilities, open descriptors, environment,
  network, processes). The supervisor checks the report against the
  expected sandbox. Nothing from the repository runs until every check
  passes; a failed check stops the session.
- **Network.** The sandbox has only loopback. Outbound traffic goes through
  a host-side proxy with an allowlist; loopback, private and link-local
  targets are refused, including names that resolve to them.
- **GitHub credentials.** Sign-in uses GitHub's device flow, on your phone,
  not on the untrusted machine. The token stays in the supervisor's memory
  (locked, excluded from core dumps) and never enters the sandbox: Git
  inside talks to a local broker that adds the credential and only allows
  fetch and push for the session's repository.
- **Lifecycle.** Closing the terminal, exiting the shell, a timeout or a
  signal ends the session. Cleanup kills every sandbox process, checks
  that none remains, wipes the token and removes all temporary state.
- **Trusted Mode.** For a repository you already have on this computer and
  trust, `--mode trusted PATH` leaves your editor and tools working on it
  where it is and gives you Gitbox's reviewed Git operations, recovery
  copies and sign-in. Local steps run as your own Git; only the network
  part of an upload or fetch runs in a sandbox, on a separate copy, so the
  repository's hooks and helpers never meet the credential. It is never
  chosen for you and nothing falls back to it. See the
  [user guide](docs/USER-GUIDE.md#trusted-mode) for what it does not
  protect against.
- **Fail closed.** If the host cannot enforce what the selected profile
  requires, Gitbox refuses to start and says why. It never silently uses a
  weaker backend or skips a control.

## Key trade-offs

- **Check the sandbox instead of trusting its flags.** Bubblewrap or a
  rootless container engine only sets the sandbox up. Gitbox inspects the
  result from inside and outside, down to the hash of the system call
  filter, before any repository code runs. The cost is that a host that
  cannot enforce the profile is refused, not served with less.
  ([Threat model, section 5](docs/THREAT_MODEL.md#5-verification-strategy-srs-42-g-62))
- **A Git broker instead of a credential helper.** A helper would have to
  hand the token to Git inside the sandbox. The broker adds it on the host
  and only for the session's repository. The token has its own memory
  page, kept out of core dumps and locked against swapping where the
  system allows it. ([D-013, D-033](docs/DECISIONS.md))
- **One exit instead of a filtered network.** The sandbox has no route
  out. A host-side proxy resolves names itself and refuses private
  addresses, so there are no firewall rules to manage and no root is
  needed. ([D-010](docs/DECISIONS.md))
- **Limits that are stated, not hidden.** The broker does not detect force
  pushes, root on the host defeats any sandbox, and the Windows mode has
  no sandbox at all.
  ([Threat model, section 6](docs/THREAT_MODEL.md#6-residual-risks-and-documented-limitations-srs-84-15))

More detail: [design](docs/DESIGN.md), [threat model](docs/THREAT_MODEL.md),
[decisions](docs/DECISIONS.md), [host-side input review](docs/PARSER_REVIEW.md).

## Status

What has been checked, and how. "Verified" means an automated test
exercised it on a real Linux host (Ubuntu 24.04, kernel 6.18); the full
list is in [PROGRESS.md](docs/PROGRESS.md).

| Area | Status |
|------|--------|
| Bubblewrap sandbox, verification before run | Verified |
| No host files, credentials or processes visible | Verified (escape probes) |
| Network allowlist, loopback/private targets refused | Verified |
| Fresh terminal, signals, terminal close ends session | Verified |
| Cleanup leaves no processes or temporary state | Verified |
| Git through the credential broker | Verified against a test GitHub server, and against real GitHub: anonymous clone, fetch and pull of a public repository, and clone, fetch, pull and push of a private one |
| GitHub device sign-in | Verified against a test server, and against real GitHub: with a GitHub App on Linux and Windows, and with an OAuth App on Linux. A network dropout while you type the code does not end it |
| Memory, process and CPU limits (cgroup v2) | Memory and process limits verified in CI by exceeding them, on Bubblewrap under a delegated cgroup and on rootless Podman; the CPU limit is checked as set, not measured. The strict profile refuses to start without them |
| Remote token revocation | At the end of each signed-in session Gitbox asks GitHub to revoke the credential (`POST /credentials/revoke`, which needs no client secret; GitHub emails you each time) and calls it confirmed only when GitHub then refuses it. Verified against a test GitHub server, and against real GitHub on Linux and Windows. With a GitHub App, GitHub ends all of your Gitbox sign-ins together, on every computer; a session that is still open says so. If GitHub does not confirm, Gitbox says so and when the credential stops working |
| Podman backend (rootless) | Verified in CI: the whole session conformance suite passes, including a killed supervisor (its container is removed at the next start) |
| Docker backend (rootless) | The whole session conformance suite passes on rootless Docker in a virtual machine (Ubuntu 24.04); it is not run in CI |
| System call filter (seccomp, amd64 and arm64) | Verified on amd64 for both backends: every refused call is tried each session and the filter's hash is checked. arm64 tables are checked at build time only |
| Push policy in the broker | Verified against a test server: deletions, tag changes and other namespaces refused; the first two also in a session with real GitHub. **Not enforced**: force pushes of a branch. Only branch protection on GitHub stops those, and GitHub Free does not enforce it for private repositories |
| Recovery snapshots and `gitbox recover` | Verified: snapshots at session end and every 5 minutes, kept through a closed terminal, a crashed sandbox, a killed supervisor and a refused push; restore writes a verified copy into a new directory. **Unverified**: power loss |
| `gitbox recover upload` | Verified against a test GitHub server: after review, creates a new `gitbox/recovery/...` branch holding exactly the planned commit, without sensitive files, and never moves an existing branch. An upload to a private repository on real GitHub is verified too |
| `--panic` | Verified: stops every running session at once, keeps workspaces and recovery data |
| Trusted Mode | Verified as an unprivileged user on Bubblewrap, and in CI on Bubblewrap and rootless Podman: a hostile repository's hooks, helpers and transports never run where the credential is, the credential is in no process's arguments or environment, outside changes refuse a reviewed plan, crashes and signals leave the repository as it was. One sign-in per session on Bubblewrap; one per operation on Podman. Get latest and upload with one sign-in are verified against a private repository on real GitHub, on Bubblewrap. **Unverified**: Docker, real desktop editors |
| Managed Mode on Windows 11 | Verified in a virtual machine (24H2) with real Git, Visual Studio 2022 and 2026 and LocalDB, against a stand-in for GitHub: download, checkpoints, upload, backups with unsaved typing, signing out by itself, removal, installation. Against real GitHub, with a public and a private repository: sign-in and its end, download, upload, combining with a teammate's work, a merged pull request, a backup brought back under another account. **Unverified**: sleep on PCs with Modern Standby |
| `--list`, `--destroy` | Unit-tested: `--destroy` asks for the repository name, refuses a workspace in use and keeps its recovery snapshots |

## Requirements

- Linux on x86_64, as an ordinary user (Gitbox refuses to run as root).
- Bubblewrap 0.8.0 or later (`--disable-userns`).
- Unprivileged user namespaces enabled. On Ubuntu 23.10 and later, AppArmor
  may restrict them; `gitbox --check` names the setting and the fix, and
  `gitbox --apparmor-profile` prints a profile an administrator can load
  so that bwrap alone may use them (the restriction stays on).
- A memory-backed runtime directory (`$XDG_RUNTIME_DIR` or `/dev/shm`).
- For the strict profile's resource limits: cgroup v2 with the memory, pids
  and cpu controllers delegated to your user (a systemd user session
  normally provides this).
- `git` on the host's `/usr` (it is used inside the sandbox).

For everyday use, troubleshooting and recovery, see the
[user guide](docs/USER-GUIDE.md).

## Install

Releases come with an installer that checks a signature and a checksum
before it installs anything, needs no root and changes no shell start-up
file. See [docs/INSTALL.md](docs/INSTALL.md), also for
[Windows](docs/INSTALL.md#windows). Until the first release, build from
source.

## Build

Go 1.26 or later, no cgo. The security core uses the standard library only; the terminal UI uses Bubbletea and the modules it needs (see D-065 in docs/DECISIONS.md).

```sh
git clone https://github.com/nishant-dd-24/gitbox.git
cd gitbox
make build          # bin/gitbox, a static binary
make check          # gofmt, go vet (also for Windows), unit tests, build
make integration    # sandbox tests; needs bwrap and an unprivileged user
```

## Usage

```
gitbox [options] [OWNER/REPO] [-- COMMAND [ARGS...]]

  --profile NAME     strict (default) | standard
  --backend NAME     bwrap | docker | podman | auto
  --docker, --podman shorthand for --backend
  --config PATH      default ~/.config/gitbox/config.json
  --log-file PATH    also write the session log to PATH (off by default)
  -v, --verbose      debug output
  --allow-debugging  let debuggers attach inside this session (off by default,
                     never set from the config file)
  --install-scripts  let npm, pnpm and Yarn run package install scripts in
                     this session (off by default in strict, on in standard)
  --no-install-scripts  stop them for this session

  --check            inspect host capabilities; no session is created
  --cleanup          remove state left by crashed sessions
  --list             list workspaces, which are in use, and their snapshots
  --destroy OWNER/REPO  delete a workspace after you type its name; its
                     recovery snapshots are kept
  --panic            stop every running session now; workspaces and
                     recovery snapshots are kept
  --version, --help

gitbox recover [list [OWNER/REPO|default]]
gitbox recover show ID
gitbox recover diff ID [--with ID2] [--files] [--sensitive]
gitbox recover restore ID [--to DIR]
gitbox recover discard ID [--yes]
gitbox recover upload ID
gitbox git OWNER/REPO status | log | branches | diff | save | upload [--replace] | get
gitbox git OWNER/REPO new-branch NAME | switch NAME | delete-branch NAME
gitbox git OWNER/REPO combine REV | conflicts [PATH] | resolve --keep mine|theirs|edited -- PATH... | finish | abort
gitbox git OWNER/REPO discard [-- PATH...] | revert REV [--parent N] | reset REV [--soft|--mixed|--hard]
gitbox git OWNER/REPO amend [-m TEXT] [-- PATH...] | copy REV [--parent N] | rearrange REV [STEP...]
gitbox git OWNER/REPO kept | forget-kept N...|--older-than AGE|--all
```

- **Recovery.** Each session keeps a snapshot of the workspace's files
  when it ends, and every 5 minutes while it runs, on the host and outside
  every sandbox. `gitbox recover restore` writes a verified snapshot into a
  new directory; it never changes the workspace. `gitbox recover upload`
  pushes one, after review and without its sensitive files, to a new
  branch `gitbox/recovery/...` that Gitbox never merges.
- **Git without Git on the host.** `gitbox git` shows the state, history,
  branches and changes of a workspace, saves checkpoints, uploads them,
  gets the latest, manages branches, combines them with guided conflicts
  and undoes work (discard, revert, reset), each in its own sandbox. Only upload and get reach
  GitHub, through the broker after sign-in. Every change asks first or is
  a plain fast-forward, takes a recovery snapshot before Git runs, and
  never overwrites newer work on GitHub or merges anything silently.
  Replacing GitHub's copy of a branch is a separate action: it lists what
  would leave GitHub, keeps it on your computer, needs the branch name
  typed, and changes nothing if GitHub moved since the review or protects
  the branch.

- **Profiles.** `strict` requires every control, including resource
  limits. `standard` runs when limits are unavailable and prints exactly
  what is `NOT ENFORCED` for that session.
- **Backends.** `bwrap` is the default. An explicitly chosen backend is
  used or refused, never replaced. `auto` tries bwrap, then rootless
  Podman, then rootless Docker, and only picks one that satisfies the whole
  profile, and says why it skipped any before it. Rootful Docker or Podman
  is never used.
- **Exit status.** A session exits with its command's status. Gitbox's
  own outcomes use the shell's codes: 124 a time limit ended the session,
  125 Gitbox refused or failed (it says why), 126 the command could not
  be run, 127 it was not found, 128+n it ended on signal n. `--check`
  exits 0 when the profile can run here and 1 when it cannot.
- **Workspaces** live under `~/gitbox/workspaces/` (configurable as
  `workspace_root`) and survive sessions; nothing else does.
- **Sign-in.** Private repositories and push need a GitHub App or OAuth
  App client ID with device flow enabled, set as `auth.client_id`. Without
  one, sessions can fetch public repositories only. A GitHub App with
  `contents: write` and `metadata: read` and expiring user tokens is the
  recommended kind: for a public repository Gitbox asks GitHub for a
  credential that reaches that repository only, and for any repository it
  asks GitHub afterwards what the credential reaches and tells you, with
  the time it stops working. An OAuth App also works, as a fallback: its
  credential reaches every repository your account can reach and may not
  expire on its own, and Gitbox says so when you sign in.

Configuration (`~/.config/gitbox/config.json`, optional; credentials are
never accepted here):

```json
{
  "profile": "strict",
  "limits": { "memory_mib": 2048, "cpus": 2, "pids": 256, "tmpfs_mib": 512,
              "timeout_minutes": 0, "idle_timeout_minutes": 0 },
  "network": { "allow": ["proxy.golang.org", "*.npmjs.org"], "upstream_proxy": "" },
  "auth": { "client_id": "" },
  "toolchain": { "extra_ro_paths": ["/opt/go"] },
  "container": { "image": "" },
  "ui": { "experience": "beginner", "interface": "auto", "explanations": true },
  "recovery": { "enabled": true, "snapshot_interval": "5m" }
}
```

The folders in `toolchain.extra_ro_paths` must be real folders, not
symbolic links.

`gitbox ui OWNER/REPO` opens the terminal interface: the changed files
and their diffs, checkpoints, upload and get latest, branches, recovery
snapshots, activity and what the sandbox enforces. `gitbox ui OWNER/REPO
--web` opens the same work in a browser instead, on 127.0.0.1 only, behind
a one-time sign-in; the sandbox cannot reach it.
`gitbox edit OWNER/REPO [PATH]` opens a terminal editor (the `editor` key,
a list of words, else `$VISUAL`, `$EDITOR`, nvim, vim, vi, nano) inside a
sandboxed session; `e` in the terminal interface does the same for the
selected file, and the web interface shows the command to run. Graphical
editors are not supported, because one would run the repository's code
outside the sandbox.
`gitbox level` shows the experience level and changes it. The level
decides what Gitbox shows and how it explains it, never what the sandbox
allows or what needs your yes.
`gitbox explain WORD` explains a Git word or a Gitbox operation in plain
words, with the technical detail after it.
`gitbox activity OWNER/REPO` lists what Gitbox changed in a workspace,
whether it reached GitHub, and how far each change can be undone.
`gitbox git OWNER/REPO kept` lists the old checkpoints Gitbox kept when a
reset, delete, amend, rearrange or replace moved past them;
`forget-kept` lets go of the ones you choose, after you type how many.

Behind a company or lab proxy, set `network.upstream_proxy` to
`http://host:port`. Gitbox ignores `HTTPS_PROXY` and the other proxy
variables, so where a token goes is decided by this file alone, and
`gitbox --check` warns when your shell sets one and this is empty. A
proxy that needs a password is not supported, because the password would
have to sit in this file.

## Security model and limits

Gitbox reduces what code in a repository, and anything that compromises
it, can reach. It does not make an untrusted machine trustworthy. Read the
[threat model](docs/THREAT_MODEL.md) before relying on it. In short:

- A compromised host kernel, root on the host, or a keylogger defeats any
  sandbox, including this one. Device sign-in keeps your GitHub password
  and second factor off the machine, but the session token is in the
  supervisor's memory while the session runs.
- During a session, code in the sandbox can push to the session's
  repository through the broker (that is the point) and reach allowlisted
  hosts. The allowlist limits where data can go, not what is sent: a
  package registry you allow can receive anything the sandbox can read.
- In the strict profile, npm, pnpm and Yarn do not run install scripts,
  because those scripts are how most malicious packages run their code.
  This is a default set through environment variables, not a wall: code
  in the sandbox can unset them, and pip, cargo build scripts and make are
  not covered. When a package's error shows it needed its script (an
  unbuilt native addon, say), Gitbox says so after the session.
- At the end of a session Gitbox asks GitHub to revoke the credential and
  says whether GitHub confirmed it. If Gitbox is killed first, the token is
  gone from memory but GitHub still accepts it until it expires: 8 hours
  for a GitHub App's token. An OAuth App's token reaches every repository
  your account can reach and does not expire on its own; Gitbox says so
  when you sign in that way, and where to withdraw it.
- Trusted Mode runs your editor and tools outside any sandbox. It keeps
  Gitbox's credential away from the repository's own hooks and helpers,
  not from a hostile program running as you.

## Roadmap

From [PLAN.md](docs/PLAN.md); the order after v0.1 was set by the project
owner.

| Phase | Scope | State |
|-------|-------|-------|
| 0–5 | Threat model, CLI, Bubblewrap sandbox, lifecycle, network and limits, GitHub sign-in and broker (v0.1) | Done |
| 6 | Rootless Docker and Podman backends, same conformance suite | Done (Docker not in CI) |
| 7 | Hardening: seccomp, push policy, repository-limited sign-in, AppArmor, git version floor, limits, parser review | Done |
| 8 | Fallbacks that never weaken a control | Done |
| 9 | Failure handling: bounded cleanup, crash detection, recovery snapshots, `gitbox recover` | Done (power loss unverified) |
| 10 | Emergency protocols: `--panic`, time limits | Done |
| 11 | Installer, signed releases, documentation | Done; first signed release pending |
| 12 | Recovery review, compare and upload (`recover diff`, `recover upload`) | Done |
| 13 | Guided Git operations (`gitbox git`) | Done (against real GitHub only in Trusted Mode) |
| 14 | Experience levels | Done |
| 15 | Terminal UI (Bubbletea) | Done |
| 16 | Local web UI | Done (looked at in Chromium with Managed Mode; not yet in other browsers) |
| 17 | Terminal editors inside the sandbox | Done; graphical editors not planned |
| 18 | Trusted Mode: a native repository with your own tools, Gitbox for Git, recovery and sign-in | Done (unverified on Docker) |
| 19 | Windows: Managed Mode for Visual Studio on shared PCs | Done; first signed release pending |

## Contributing

Issues and pull requests are welcome. Every change must pass `make check`;
sandbox changes must also pass `make integration` as an unprivileged user.
Commits are small and self-contained. A security property is only claimed
when a test demonstrates it; anything that cannot be tested on the
available hosts is marked UNVERIFIED, never assumed.

Please do not report security problems in a public issue; contact the
maintainer privately first.

## Licence

[MIT](LICENSE).

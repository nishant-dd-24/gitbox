# Trusted Mode: research and design

Design for the Trusted Mode addendum ([Trusted-Mode-Addendum.md](Trusted-Mode-Addendum.md)), written before any
code as its §12 requires. Decisions: DECISIONS.md D-071 to D-077. Tasks: PLAN.md Phase 18.
Status: **accepted** (Nishant, 16 Dec: "Build as proposed"). §8's three questions were answered as recommended.

Terms. *Supervisor*: the `gitbox` process the user starts. *Native repository*: the user's own working tree and
`.git` at the path they name. *Network step*: the only part of an operation that reaches GitHub. *Local step*:
everything else.

## 0. Findings that shape the design

| # | Finding | How it was established |
|---|---|---|
| F1 | Every Git operation already goes through one service: `internal/app` builds a request, a `Runner` runs the `__gitop` helper, `gitop.Run(dir, remote, in)` does the work. The helper takes the repository directory and the remote URL as arguments, so it can run against any directory. | Code read (`internal/app/app.go`, `internal/gitop/inside.go`) |
| F2 | Network operations already name the remote explicitly: fetch is `git fetch <broker-url> +refs/heads/*:refs/remotes/origin/*`, push is `git push <broker-url> ...`. They never use the repository's `origin` URL, so the user's remote configuration needs no change. | Code read (`inside.go` 625–760) |
| F3 | A sign-in happens per network operation, and its token is wiped when that operation's session ends. No token lives between operations. | Code read (`session.go` 235–246, `startBroker`) |
| F4 | A repository's configuration can make `git` run programs during fetch and push even with hooks off: `core.alternateRefsCommand`, `core.fsmonitor`, `credential.helper`, `core.sshCommand`, `protocol.ext` transports, `remote.*.uploadpack`/`receivepack`, the `reference-transaction` hook, `gc.auto`/`maintenance.auto`, `include.path`/`includeIf` pulling more of the same. Listing and overriding each with `-c` depends on the list being complete, and new Git releases add keys. | Git documentation (git-config(1), githooks(5)); D-022 already relies on this for Isolated Mode |
| F5 | A *transfer repository* removes that dependence. A bare repository whose configuration Gitbox writes, with the native repository's `objects/` listed in `objects/info/alternates` and bound read-only, can push to and fetch from GitHub; the native repository then exchanges with it by a local `git push`/`git fetch` that never reaches the network. Prototype (16 Dec, `/tmp`, removed): native → transfer → remote push, a third party's commit fetched remote → transfer → native, native `objects/` read-only during the network step, `git fsck --strict` clean, native `origin` unchanged, the native `pre-push` hook ran in the local step with no credential present. Transfer repository after one fetch: 40 KiB. | Prototype, shell |
| F6 | GitHub's revoke endpoints that take a client ID (`DELETE /applications/{client_id}/token` and `/grant`) need the client secret, for OAuth App tokens and GitHub App user tokens (`ghu_`) alike. A public client cannot use them (D-012 stands). | docs.github.com, REST "OAuth authorizations", read 16 Dec |
| F7 | GitHub's credential revocation endpoint (`POST /credentials/revoke`) takes a token without authentication and accepts `ghu_`, `gho_` and `ghp_`. It answers `202 Accepted` (queued, not confirmed), allows 60 requests an hour per address, and GitHub notifies the credential's owner of each revocation. A public client *can* revoke its own token this way, at the cost of a notice per revocation. | docs.github.com, REST "Revocation", read 16 Dec; body `{"credentials":[...]}`, an authenticated call gets 403. Called by Gitbox since 18.14 (D-084), tested against a fake GitHub only. UNVERIFIED against real GitHub. |
| F8 | A process with `PR_SET_DUMPABLE` 0 cannot be ptraced, and its `/proc/PID/mem` and `environ` cannot be read, by other processes of the same user without `CAP_SYS_PTRACE`. The supervisor already sets this (D-033). | ptrace(2), proc(5). To be checked by a test (PLAN 18.9). |
| F9 | A Unix socket in a 0700 directory is reachable by every process of the same user, and a same-user process can join a user namespace that user owns. Neither a socket path, a peer check on PID namespaces, nor a secret in a 0600 file separates Gitbox's own Git from a hostile process of the same user. | Kernel semantics: user_namespaces(7), unix(7) |

## 1. Product model and mode selection (D-071)

- Two modes, chosen per command: `--mode isolated` (OWNER/REPO, today's behaviour) and `--mode trusted` (a path).
- **Default: Isolated** (accepted 16 Dec, §8). Documented in `--help`, README and USER-GUIDE.
- A path operand without `--mode trusted` is refused with the exact flag to add; OWNER/REPO with `--mode trusted` is refused. Nothing infers a mode.
- No fallback in either direction. A failed Isolated start says why and stops; it never offers or starts Trusted Mode.
- Commands in Trusted Mode: `gitbox --mode trusted PATH` opens the interface named by `ui.interface` (there is no shell to open); `gitbox ui --mode trusted PATH [--web]`; `gitbox git --mode trusted PATH OP...`; `gitbox recover`, `gitbox activity` take the path the same way. `gitbox edit` is Isolated only.
- The mode is written in `session.json`, the journal, `--list` (Gitbox has no separate `--status` command), every log line's session header, and shown on every TUI and web screen as a standing line: "Trusted Mode: your editor and tools run outside any sandbox. Gitbox handles Git and sign-in."
- Configuration specific to Trusted Mode (§3) is validated before anything starts.

## 2. Credential brokerage and the Git trust boundary (D-073), for review

### 2.1 What is protected, from what

| Who runs Git | Mediated by Gitbox? | Can it use Gitbox's credential? |
|---|---|---|
| 1. Gitbox's own operations (CLI, TUI, web) | Yes | Only the network step, through the broker, for one repository, under the push policy (D-039) |
| 2. The user's own `git`, IDE, terminal | No. Gitbox installs no credential helper, changes no Git configuration and sets no environment. They use whatever credentials the user already has. | No |
| 3. Programs the repository runs (hooks, filters, fsmonitor, helpers, build scripts) | No | No: none of them ever runs in a process that can reach the broker or holds the token |

The claim is exactly row 3 plus the absence of any copy of the token outside the supervisor. **Not claimed** (F8, F9, addendum §7): protection from a hostile process of the same user. Such a process cannot read the supervisor's memory (F8) but can connect to the broker's socket during the seconds a network step runs and push within the policy, or simply use the user's own credentials, editor or terminal. TR-AUTH-005 is met in this sense only: the broker distinguishes Gitbox's network step from repository-controlled execution, not from same-user malware.

### 2.2 The design

```
 supervisor (user's own namespaces, non-dumpable, holds the token only during a network step)
   │
   ├─ local step: `gitbox __gitop` on the native repository, as the user's own git would run
   │     (hooks, filters, signing as configured; no token exists in this process or its environment)
   │
   ├─ transfer: native ⇄ transfer repository, local git push/fetch, no network
   │
   └─ network step: sandbox (bwrap or rootless Podman, same verification as Isolated Mode)
         binds: transfer repository rw, native objects/ ro, broker socket; nothing else from the host
                (objects/ must be the repository's own .git/objects: a link there, or a .git/commondir,
                would bind another folder, so the session is refused; checked at the start and again
                before every network step)
         runs:  `git` with GIT_CONFIG_NOSYSTEM, GIT_CONFIG_GLOBAL=/dev/null, a config Gitbox wrote,
                core.hooksPath=/dev/null, no network but the broker
         broker (supervisor) adds Authorization for OWNER/REPO only, applies D-039, exists only for this step
```

1. **Sign-in** as today (D-040): device flow per network step, GitHub App preferred, OAuth App fallback. The token is kept outside the Go heap (D-033) for the step's duration and wiped when it ends.
2. **Upload.** Local step: Gitbox's checks and plan as in Isolated Mode, then `git push <transfer> <branch>:refs/heads/<branch>` from the native repository (the user's `pre-push` hook runs here, with no credential, which matches what `git push` would do natively). Network step: from the transfer repository, `git push <broker-url>` with the lease and the old id from the native `refs/remotes/origin/<branch>` copied into the transfer repository first. Afterwards the local step updates `refs/remotes/origin/<branch>`.
3. **Fetch / get latest.** Network step: `git fetch <broker-url> +refs/heads/*:refs/remotes/origin/*` into the transfer repository. Local step: `git fetch <transfer> +refs/remotes/origin/*:refs/remotes/origin/*` in the native repository, then any merge or fast-forward as a separate local step.
4. **Recovery upload** (D-052): the snapshot is staged into the transfer repository by the existing host-side object writer (`internal/gitobj`), and the network step pushes the one planned commit, creation only.
5. The transfer repository lives in the session's runtime directory (tmpfs, 0700), is created per network step and removed after it, and is swept by `--cleanup` after a crash (D-076).

Why this shape:
- Repository-controlled code (F4) never meets the broker, without depending on a complete list of dangerous keys. The native `.git` is not even mounted in the network step; only its object store, read-only.
- The sandbox for the network step is there for the credential, not to satisfy an abstraction (addendum §3.2): it keeps the user's `~/.gitconfig`, environment (`SSH_AUTH_SOCK`, `GIT_*`, proxies) and home directory away from the only process that talks to the broker, and it is the same verified sandbox the conformance suite already covers.
- Local steps run as the user's Git would, so hooks, `git-lfs` filters, commit signing and the user's configuration work (addendum §9), and nothing is claimed about them.
- The broker, its push policy, sign-in and token handling are the Isolated Mode code unchanged.

### 2.3 Alternatives considered

| Option | Why not |
|---|---|
| A credential helper or `GIT_ASKPASS` for the native repository | Hands the token to `git`, which hooks and helpers can read (TR-AUTH-010) |
| Broker on 127.0.0.1 TCP for the native `git` | Reachable by every local user; repository configuration still runs in the process that reaches it |
| Network step in the native repository with a list of `-c` overrides | Correct only while the list is complete (F4) |
| Every step, local ones too, in a sandbox | Breaks hooks, LFS and signing that need the user's home and agents, for no credential gain (no token exists in local steps); addendum §3.2 asks not to sandbox merely for symmetry |
| No sandbox at all for the network step, transfer repository only | Workable, but the process talking to the broker would inherit the user's global Git configuration and environment unless each is scrubbed; the sandbox removes them wholesale and is already verified |
| Long-lived broker for the whole session | A larger window for same-user processes (F9) with no benefit, as sign-in is per step (F3) |

### 2.4 Revocation (TR-AUTH-007/008)

- Client-ID endpoints need the secret (F6): not usable.
- `POST /credentials/revoke` (F7) works without the secret. Accepted (D-073 b, Nishant 16 Dec; it also applies to Isolated Mode): after each network step, submit the token for revocation and report "remote revocation: requested (GitHub accepted it; GitHub emails you each time)", then confirm with `GET /user` answering 401, reported as "confirmed" or "not confirmed yet". Cost: one notification from GitHub per network step and the 60-an-hour limit per address. Without it: local wipe, and the report says "remote revocation: not done; this GitHub App credential stops working at HH:MM" or, for an OAuth App credential, "does not expire; withdraw it at github.com/settings/applications".
- Either way, a crash, power loss or network failure leaves the token valid until expiry, and the next start says so (addendum §5.2).

### 2a. One sign-in per session: the courier (D-078, 16 Dec)

Nishant asked to keep the signed-in network process alive, idle, for the whole session, so that he signs in once, and to have it destroyed with the session. That replaces the per-step sign-in of §2 in Trusted Mode:

```
supervisor (user's namespaces, non-dumpable, holds the token in the broker)
   ├─ local steps: the user's git, native repository ⇄ transfer repository, no credential
   └─ courier sandbox (started by the first fetch or upload, idle in between)
         binds: runtime/transfer-area rw, native objects/ ro; nothing else from the host
         fd:    one end of a socket pair; each Git connection is a new socket sent over it
         runs:  `gitbox __courier`: one request at a time, each in a fresh transfer
                repository under the area, removed afterwards
```

| | Per step (§2, still used on Podman and Docker) | Courier (D-078) |
|---|---|---|
| Sign-ins | one per fetch or upload | one per session, again after the token expires (8 h) |
| Token lifetime in memory | seconds | the session |
| Broker reachable by | anything of the same user that finds the socket path during the step | only the courier: there is no path |
| GitHub revocation emails | one per operation | one per session |
| After a crash | token valid until expiry | the same, for a token that lived longer |

The courier dies with the session through `--die-with-parent`, the parent-death signal on the backend process and the session cgroup; `--cleanup` and the next start sweep what a dead session left.

The broker is reached only through descriptor 7, a socket pair the supervisor creates; the port forwarder inside sends a new connected socket over it for each Git connection. No file in the runtime directory leads to the broker. Podman and Docker cannot pass the descriptor yet, so there a session signs in for each operation instead (§2b), and says so.

### 2c. When Gitbox crashes (D-080, 16 Dec)

The courier is killed with Gitbox. The token is not revoked: it exists only in Gitbox's memory, and Nishant chose not to have a separate guard process hold a copy. GitHub stops accepting it at the expiry it reported at sign-in (8 h for a GitHub App user token while the app's token expiry is on; none for an OAuth App token from the fallback sign-in, which works until the user removes it in GitHub's settings).

What a crash leaves, and how each part is covered (D-081):

| Concern | What Gitbox does | Checked by |
|---|---|---|
| Token lifetime | Expiry from GitHub's `expires_in`, never assumed; recorded without the secret in session.json | TestCrashAdvice, TestTrustedCourierCrash |
| Stale state | The next start, `--cleanup` and `--panic` remove it and say what GitHub still accepts | TestTrustedCourierCrash |
| Every sandbox process ends | Parent-death kill, the sandbox's process namespace, the session cgroup where available | TestTrustedCourierCrash, TestCrashKillsDetachedProcesses |
| Honest wording | "wiped from memory" and "nothing withdrew it from GitHub", never "revoked" | TestCrashAdvice |
| No copy on disk, swap, dumps, logs | Sandbox never holds it; locked, undumpable, zeroed region; non-dumpable supervisor; core limit 0; memory-backed runtime dir; never logged | Credential searches in the Trusted tests; non-dumpable check in TestTrustedCourierCrash |

Known limit: each request's Authorization header is a short-lived Go string outside the locked region and could be swapped; encrypted swap or no swap closes it.

### 2b. Sign-in for every operation, opt-in (D-079, 16 Dec)

Nishant asked for a stricter choice for people who would rather sign in for every upload and fetch than keep a sign-in for the session. `--sign-in-every-time`, or `"trusted": {"sign_in": "every-operation"}` in the configuration, selects the per-step design of §2: no courier, a fresh sandbox, sign-in and transfer repository per operation, the token revoked as soon as the step ends. The default is `session` (§2a). The interfaces show the policy beside the mode, and Podman and Docker always use every-operation (checked in CI on Podman; Docker UNVERIFIED).

## 3. Native repository access (D-074)

- **Opening.** `PATH` is resolved with symlinks once, then held by its device and inode. Refused: not a directory owned by the invoking user; no `.git` directory (a `.git` *file*, as in worktrees and submodules, is refused in the first version, with the reason); a bare repository; `$HOME` itself or `/`; anything inside Gitbox's workspace root or state directory (Isolated workspaces stay Isolated); a repository already open in another Gitbox Trusted session.
- **Registry.** The first open records `{path, dev, ino, uid, github: OWNER/REPO or none, opened}` in `state/trusted.json` (0600). The GitHub repository is read from the native `origin` URL (`https://github.com/O/R(.git)`, `git@github.com:O/R(.git)`, `ssh://git@github.com/O/R`) and shown for the user to confirm with y; anything else means local only, and network operations are refused with the reason. A later open whose device or inode differ, or whose `origin` changed, asks again.
- **Locks.** Gitbox takes its own lock per repository in its state directory, never in the repository. Git's own locks (`index.lock`, `HEAD.lock`, ref locks, `shallow.lock`) are never created by hand, removed or waited out: an operation that meets one stops and says which file and that another program is using Git here (TR-REPO-006), and the activity history records nothing.
- **Change detection** (TR-REPO-004/005). A host-side fingerprint read without running Git and without following symlinks: `HEAD`, the checked-out ref's value, `packed-refs`, the index file's trailing checksum, the presence of `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `rebase-merge/`, `rebase-apply/`, and the working tree's status hash from the last read. The TUI and web UI look every 2 s and reread status when it changes; the look also runs a read-only status, since the host-side fingerprint cannot see a new file or a first edit to a tracked file (D-082). Every confirmed plan carries the fingerprint it was made from; the helper refuses to carry out a plan whose fingerprint no longer matches ("the repository changed after the review; review again"), which extends the existing stale-plan refusals to changes made outside Gitbox.
- **Unfinished work** found at open (a merge, rebase, cherry-pick or revert in progress, by anyone) is shown first, with the same choices Isolated Mode offers.

## 4. Recovery against the native repository (D-075)

- Store `state/recovery-trusted/<first 16 hex digits of sha256(dev:ino:path)>`, a directory of its own so that no workspace name can reach it (a workspace called `trusted` would have met `recovery/trusted/`); listings name the path.
- Snapshots: before every write operation (as today), when a Trusted session starts, and when it ends; no periodic snapshots (the user's tools, not Gitbox, run the code that could lose work). Local only; independent of sign-in (TR-REC-002).
- The file list comes from the local step (`git ls-files -z --others --exclude-standard` plus tracked changes), checked host-side to stay inside the repository.
- Concurrent writes (TR-REC-005): each file is opened without following links, `fstat`ed before and after copying; a file whose size, mtime or inode changed is copied again, up to three times, then kept as copied and listed as *changed while copying* in the manifest and in the snapshot's summary.
- Restore never writes into the native repository: it writes a verified copy into a new directory, as today (TR-REC-006). Uploads remain explicit and reviewed, and listings label local snapshots and uploaded recovery branches differently (TR-REC-007).

## 5. Process, namespace and descriptor model (D-072)

| Part | Namespaces | Filesystem | Descriptors and IPC | Environment |
|---|---|---|---|---|
| Supervisor | The user's own; no unshare | Reads the native repository (fingerprint, snapshots); writes only its state and runtime directories | stdin/stdout/stderr; the broker's listening socket during a network step; pipes to children | Inherited, but never passed on as is to a sandbox |
| Local step (`gitbox __gitop`, then `git`) | The user's own | The native repository, with the user's Git configuration | Request and result pipes only; every other descriptor closed (`internal/fdguard`) | The user's environment minus `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` and other `GIT_*` location overrides; plus Gitbox's fixed settings (no pager, no prompt, `GIT_EDITOR=true`) |
| Network step | New user, PID, mount, network, IPC, UTS and cgroup namespaces, seccomp filter, as in Isolated Mode | Transfer repository rw; native `objects/` ro; the Gitbox binary ro; nothing from `$HOME` | Request/result pipes; the broker socket bound in | Built from scratch (`internal/backend/env.go`) |

Native development processes can read and write the repository at any moment (addendum §3.3 item 5); §3's fingerprint and plan checks are the only defence, and they narrow the race, not close it. This is stated in the user guide.

## 6. Session lifecycle and cleanup (D-076)

- A Trusted session is the supervisor's life: from `gitbox ... --mode trusted PATH` to its exit. It has a session id, a journal and a runtime directory like an Isolated session, and its own Gitbox lock on the repository.
- Gitbox-managed processes are only: local-step `git` children (process group of the helper) and network-step sandboxes. Cleanup ends those by their recorded pids and sandbox handles. It never signals any other process, the user's editor included.
- Normal end: wait for the running step (a local Git step is never stopped part way, D-083), remove the transfer repository, close any broker, wipe any token, take the end snapshot, remove the runtime directory, release the lock, report each step's state (D-062's report).
- Crash: the next start and `--cleanup` find the dead session in the journal, sweep its runtime directory (transfer repository, sockets), report the snapshots it left, report any Git operation left in progress in the repository, and say that a credential from an interrupted network step stays valid until expiry. `--panic` ends Trusted sessions too and touches no repository.
- Never removed: the repository, the user's Git configuration and credential stores, anything outside Gitbox's own directories.

## 7. Interfaces (addendum §3.2) mapped to the code

| Addendum | Gitbox |
|---|---|
| ExecutionBackend | `backend.Backend` (bwrap, Docker, Podman), used by Isolated sessions and by Trusted network steps |
| WorkspaceProvider | `workspace.Manager` (Isolated); a new `trusted.Registry` (Trusted) |
| RepositoryProvider | `app.Runner`: the sandboxed runner (Isolated); a native runner for local steps (Trusted) |
| CredentialProvider | `auth` (sign-in, token) and `broker` (D-013, D-039), shared |
| SessionProvider | `session.Run` (Isolated); a Trusted session around the interfaces (journal, runtime directory, cleanup report shared) |

`internal/app` stays the only home of Git workflows (D-047); both modes run the same requests through the same helper and the same conformance tests (acceptance criterion 12).

## 8. Questions put to Nishant, answered 16 Dec ("Build as proposed")

1. Default mode: Isolated.
2. Remote revocation through `POST /credentials/revoke`, in both modes, accepting an email from GitHub each time (§2.4); once per sign-in since D-078 (D-084).
3. Local steps in Trusted Mode run as the user's own Git (hooks, filters, signing, the user's configuration), not in a sandbox (§2.2).

## 9. The addendum's test list (§10), mapped to tests (16 Dec)

Tests marked *gbtest* need an unprivileged user (Gitbox refuses root); CI runs them that way, on bwrap and rootless Podman. *Integration* means `go test -tags integration ./test/` with a built `gitbox`.

| §10 item | Test |
|---|---|
| Native repository discovery | TestOpenRefuses, TestOpenAndMoved, TestOriginOf, TestGitHubOf, TestTrustedGitLocal (first-open question) |
| Concurrent file modifications | TestRefusedAfterOutsideChange, TestTrustedPlanRefusedAfterOutsideChange, TestTrustedTUI and TestTrustedWeb (another program's file shows within seconds) |
| Concurrent Git operations; repository lock handling | TestGitLocks, TestLockRepo, TestTrustedGitRefusals (a busy Gitbox lock; Git's lock file named and left alone) |
| External branch changes; external commits and working-tree changes | TestRefusedAfterOutsideChange (switch, commit, staging, new file, edit), TestStateSeesGitChanges, TestFilesSeesEdits |
| Credential leakage: environment, process arguments, logs | TestTrustedNetworkSteps, in both sign-in policies: the arguments and environment of the supervisor and of every readable process below it while the sandbox runs, the pre-push hook's and every hostile program's environment, the session's messages and log |
| Malicious hooks, credential helpers, external transport helpers | TestTrustedNetworkStep, TestTrustedCourier, TestTrustedNetworkSteps/*/hostile (both sign-in policies), TestNetworkStepIgnoresTheNativeRepository |
| Credential cleanup after normal termination | TestTrustedNetworkSteps (one wipe per sign-in, nothing left in transfer areas or the repository) |
| Cleanup after abnormal termination | TestTrustedCourierCrash, TestCrashKillsDetachedProcesses, TestTrustedCrashSweep, TestTrustedPanic |
| Remote revocation failure | TestRevocationFailure (GitHub answers 422 or 500: the session ends cleanly, the copy is wiped, the message says not done and when the credential stops working, the request is not retried), TestRevoke and TestRevokeUnreachableOrRedirected (queued, still working, rate limited, redirected, unreachable), TestRevocationReport (no message says revoked) |
| Recovery after unexpected termination | TestTrustedPanic (the next start reports the interrupted session, keeps the repository as left, resolves the journal) |
| Recovery with uncommitted modifications and untracked files | TestSnapshotNative, TestTrustedGitLocal |
| Recovery during concurrent external modifications | TestCaptureNamesChangingFiles and the Recheck tests in recovery (a file that keeps changing is named, never called complete), TestCaptureWaitsForAFileBeingWritten (a file emptied and then written) |
| Recovery when remote authentication is unavailable | Snapshots are local only and never sign in: TestTrustedGitLocal and TestTrustedRecover run with no origin and no sign-in |
| Preservation of native repository contents | TestTrustedPanic, TestTrustedSignals, TestTrustedCrashSweep (an uncommitted edit, Git's lock file and MERGE_HEAD survive); `git fsck --strict` after the hostile runs |
| Normal shutdown | TestTrustedGitLocal (journal ends clean), TestTrustedCrashSweep (no runtime directory left) |
| SIGINT, SIGTERM and SIGHUP | TestTrustedSignals (at a question: nothing done; during a commit: the commit completes), TestLocalStepFinishesWhenCancelled |
| Supervisor failure | TestTrustedCourierCrash, TestTrustedPanic |
| Orphaned Gitbox-managed processes | TestCrashKillsDetachedProcesses, TestLocalStepLimitEndsItsGroup (a hook's background child ends with its step) |
| Stale runtime files; stale authentication state | TestTrustedCrashSweep; TestCrashAdvice and TestTrustedCourierCrash (what GitHub still accepts after a crash) |
| Different native editors | Simulated: another program writes files while the TUI and web interface are open (TestTrustedTUI, TestTrustedWeb). UNVERIFIED with real editors on a desktop |
| Existing Git configurations | TestTrustedGitLocal (the repository's own identity over the global one), TestNativeEnv (Git's location overrides removed, the user's files kept) |
| Repositories with hooks and custom helpers | TestNativeWriteRunsHooksWithoutLeakedDescriptors, the hostile runs above |
| Ongoing merge or rebase operations | TestTrustedOutsideRebase (a rebase the user's Git left at a conflict: shown, then aborted), TestTrustedCrashSweep (a merge reported), the merge and conflict journeys of internal/app run through the native runner with `GITBOX_BIN` |

## 10. Notes for users and reviewers

- `recovery.enabled` must be true: Trusted Mode works on the user's only copy, so a session refuses to start without recovery copies (D-075).
- Gitbox passes no Git identity of its own in Trusted Mode: the user's own Git picks the name and email, the repository's setting included.
- A `git status` run by another program can refresh and rewrite the index; that counts as an outside change, and a plan reviewed before it is refused (D-074 b).
- Discarding a Trusted copy removes contents no remaining copy refers to, under the folder's session lock; while a session of that folder runs, they are removed by a later discard. A store whose folder Gitbox no longer knows keeps its contents.

## 11. Acceptance criteria (addendum §11), checked 16 Dec

| # | Criterion | Evidence |
|---|---|---|
| 1 | Open an existing native repository without relocating or duplicating it | TestTrustedGitLocal, TestOpenAndMoved: the folder is used in place; the only copies are recovery copies in Gitbox's state directory and a transfer repository that holds no working tree |
| 2 | Continue coding in an independently launched editor | Gitbox never signals other processes (§6); TestTrustedTUI and TestTrustedWeb show another program's edits within seconds. Real desktop editors UNVERIFIED |
| 3 | Inspect repository state and perform supported Git operations | Every `internal/app` journey runs through the native runner under `make integration` (18.6); upload and fetch through TestTrustedNetworkSteps |
| 4 | External modifications detected and handled safely | TestRefusedAfterOutsideChange, TestTrustedPlanRefusedAfterOutsideChange, TestGitLocks, TestTrustedGitRefusals, TestTrustedOutsideRebase |
| 5 | Authenticate without exposing reusable credentials to development processes | TestTrustedNetworkSteps (both policies, normal and hostile repository: no credential in any process's arguments or environment, hostile hooks and helpers never run where it is), TestNetworkStepIgnoresTheNativeRepository. Same-user processes are not excluded (THREAT_MODEL §7) |
| 6 | The session ends without ending the user's environment | TestTrustedSignals, TestTrustedPanic, TestTrustedCrashSweep: cleanup ends only Gitbox's own processes and never touches the repository |
| 7 | Ephemeral authentication state cleaned up after termination | Normal end: wipe checked and remote revocation requested and confirmed against a fake GitHub (TestTrustedNetworkSteps, TestRevocationFailure). Crash: TestTrustedCourierCrash, TestCrashAdvice (wiped with the process; GitHub still accepts it until expiry, and the user is told). Real GitHub UNVERIFIED |
| 8 | Local recovery data survives session termination | TestTrustedPanic, TestTrustedCrashSweep, TestTrustedRecover |
| 9 | Git safety workflows consistent across both modes | The same `internal/app` requests, plans and refusals in both modes (D-047); TestProblems for the wording that differs |
| 10 | The user is told Trusted Mode's limits | The standing line on every TUI and web screen and the three statements in the Inspector, on the page in Details (18.11, TestTrustedModeShown), `--help`, USER-GUIDE "Trusted Mode", README, THREAT_MODEL §7 |
| 11 | No automatic downgrade from Isolated to Trusted | Mode parsing refuses a path without `--mode trusted` and never infers a mode; no code path starts Trusted after a failed Isolated start (D-071; TestParseModeValid, TestParseModeInvalid) |
| 12 | Shared Git conformance tests pass in both modes | The app journeys run with `GITBOX_BIN` through the sandboxed runner and the native runner (18.6), in CI |

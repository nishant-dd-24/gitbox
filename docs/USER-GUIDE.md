# Gitbox user guide

Gitbox opens a GitHub repository in a sandbox on a Linux machine you may
not trust, lets you work in it, and leaves no credentials, keys or
configuration behind. This guide covers everyday use. The README has the
full option list; `docs/DESIGN.md` and `docs/THREAT_MODEL.md` explain how
it works and what it does not protect against.

## First run

1. Install it ([INSTALL.md](INSTALL.md)) and run `gitbox --check`. It
   starts nothing; it says which backends and profiles this machine can
   run, and for each failed line, what to change. If the verdict for your
   profile is not satisfied, see [Troubleshooting](#troubleshooting).
2. Open a repository: `gitbox octo/hello`. Gitbox clones it into a
   workspace on first use and starts a shell inside the sandbox with the
   repository at `/workspace`. Leave the shell (`exit`, or close the
   terminal) and the session ends: every process in it is stopped and its
   temporary state is wiped. The workspace stays for next time.
3. Run one command instead of a shell: `gitbox octo/hello -- make test`.
   The session exits with the command's status, so this works in scripts.

With no repository, `gitbox` opens an empty default workspace.

`gitbox ui OWNER/REPO` (or `default`) opens the terminal interface: the
changed files, a key list (`?`) and a finder (`:`) that reaches every
operation. It needs a terminal of at least 80 by 24. On the workbench,
enter shows a file's changes, space marks files, `c` saves a checkpoint
(of the marked files, or of every change), `u` uploads, `g` gets the
latest and `b` lists the branches to switch to or start (`n`). Each shows
what it would do and waits for your yes before it changes anything; when
GitHub needs you to sign in, the code and where to enter it are on the
screen. The Activity tab (`2`) lists the branch's checkpoints and what
Gitbox changed. Operations the interface does not run yet show the
command that does. Set `ui.interface` to `cli` if you prefer the commands
alone.

Gitbox has three experience levels: beginner, advanced and expert. Run
`gitbox level` to see what each shows and pick one; until you do,
beginner is used. You can change it any time, for example
`gitbox level advanced`. The level only changes what Gitbox shows and how
much it explains. The sandbox, the checks and every question Gitbox asks
before changing something are the same at every level.

Gitbox explains each Git operation before it asks you to confirm. To see
fewer explanations, set `ui.explanations` to false in the configuration;
warnings about what an operation throws away or sets aside are still
shown. `gitbox explain WORD` explains a Git word (`gitbox explain rebase`)
or a Gitbox operation, with the technical detail.

`gitbox activity OWNER/REPO` (or `default`) lists what Gitbox changed in a
workspace, newest first. Each entry says whether the change stayed on
this computer or reached GitHub, and whether it can be undone, partly
undone or not, with how. Something uploaded to GitHub is never called
undoable, because others may already have it. The list is kept on this
computer only.

## Signing in

Public repositories need no sign-in to clone and fetch. To push, or to
open a private repository, Gitbox signs you in to GitHub with the device
flow: it prints a short code and the address `github.com/login/device`,
you enter the code there in any browser (on your phone, if you do not trust this
machine with your GitHub password), and the session gets a credential
that lives only in Gitbox's memory and is wiped when the session ends.
Nothing inside the sandbox can read it: Git reaches GitHub through Gitbox.

This needs a client ID in `auth.client_id` (see the README). With a GitHub
App, the credential is limited to the repository when GitHub allows it and
expires within 8 hours; Gitbox tells you what it reaches and when it
stops. With an OAuth App, it reaches every repository your account can
reach, and Gitbox says so.

## What the sandbox allows

- Files: the workspace at `/workspace`, read-write; system tools read-only;
  a private, size-limited `/tmp`. Nothing else from your home directory.
- Network: none by default. Git to GitHub goes through Gitbox. Package
  registries and other hosts are opened in `network.allow`, for example
  `"allow": ["proxy.golang.org", "registry.npmjs.org"]`.
- Pushes: branches can be created and updated and tags created. Deleting
  a branch or tag, changing a tag, and refs outside branches and tags are
  refused. Force pushes are **not** blocked yet.
- Package install scripts (npm, pnpm, Yarn) do not run in the strict
  profile unless you pass `--install-scripts`. Some packages need theirs
  to build or download part of themselves; when the session's output
  shows one of the messages such packages print, Gitbox explains this
  after the session and gives the command to try again with scripts on.

## Profiles and backends

`strict` (the default) runs only when every protection is in force,
including memory, process and CPU limits. `standard` also runs without
the limits, and prints what is `NOT ENFORCED` at the start of the session.
Gitbox never weakens a profile quietly.

`bwrap` (Bubblewrap) is the default backend. `--podman` and `--docker` use
a rootless container engine instead; they need `container.image` set to
an image pinned by digest (`contrib/container/Containerfile` builds one),
and Gitbox never pulls it for you. `--backend auto` picks the first
backend that satisfies the whole profile and says why it skipped others.

## Workspaces

`gitbox --list` shows your workspaces, which one a running session is
using, and how many recovery snapshots each has.
`gitbox --destroy octo/hello` deletes one after you type its name; it is
refused while a session uses it, and its recovery snapshots are kept.

## When something goes wrong

**Your work is kept.** Every session snapshots the workspace's files when
it ends and every 5 minutes while it runs, outside the sandbox. That
covers a closed terminal, a crash, a killed process and a push GitHub
refused. If a session was interrupted, the next one for that repository
says so and names the snapshot. The interval is `recovery.snapshot_interval`
in the configuration. Setting `recovery.enabled` to false keeps no copies,
and then Gitbox refuses Git changes, because each one takes a snapshot
first.

```sh
gitbox recover                    # snapshots, newest first, and interrupted sessions
gitbox recover show ID            # its files, branch and commit
gitbox recover diff ID            # what differs from the workspace now
gitbox recover restore ID         # a verified copy in a new directory
gitbox recover discard ID         # delete one (asks you to type its ID)
gitbox recover upload ID          # push it to a new branch on GitHub, after review
```

Restoring never touches the workspace; copy back what you need.

## Git operations

`gitbox git` works on a workspace without a session and without running
Git on your computer: each command runs Git in its own sandbox and Gitbox
checks its answer before showing it. Only `upload` and `get` reach
GitHub, through the session's broker, after you sign in.

```sh
gitbox git OWNER/REPO status              # changed files and the branch
gitbox git OWNER/REPO log [--limit N]     # the latest checkpoints
gitbox git OWNER/REPO branches            # branches here and on GitHub
gitbox git OWNER/REPO diff [-- FILE...]   # changes since the last checkpoint
gitbox git OWNER/REPO save [-m TEXT] [-- FILE...]
gitbox git OWNER/REPO upload               # send checkpoints to GitHub
gitbox git OWNER/REPO upload --replace     # make GitHub's copy match yours
gitbox git OWNER/REPO get                  # get the latest from GitHub
gitbox git OWNER/REPO new-branch NAME [--from REV]
gitbox git OWNER/REPO switch NAME
gitbox git OWNER/REPO delete-branch NAME
gitbox git OWNER/REPO combine REV          # bring another branch in
gitbox git OWNER/REPO conflicts [FILE]     # what is left, or both versions
gitbox git OWNER/REPO resolve --keep mine|theirs|edited -- FILE...
gitbox git OWNER/REPO finish | abort
gitbox git OWNER/REPO discard [-- FILE...]  # back to the last checkpoint
gitbox git OWNER/REPO revert REV           # undo a checkpoint, keep history
gitbox git OWNER/REPO reset REV [--hard]   # move the branch back
gitbox git OWNER/REPO amend [-m TEXT] [-- FILE...]  # change the last checkpoint
gitbox git OWNER/REPO copy REV             # repeat a checkpoint here
gitbox git OWNER/REPO rearrange REV [STEP...]  # reorder, drop or fold checkpoints
gitbox git OWNER/REPO kept                 # checkpoints Gitbox kept for you
gitbox git OWNER/REPO forget-kept 2 5      # stop keeping some (or --older-than 30d, --all)
```

`save` shows what the checkpoint will hold and a suggested description,
and saves only after you answer `y`. A recovery snapshot of the workspace
is taken first. The checkpoint is recorded with the project's own name and
email, or else with yours from `git config --global`.

`upload` lists the checkpoints on the current branch that GitHub (as last
checked) does not have, says which changed files are not in a checkpoint
and stay behind, and uploads only after you answer `y`. It never replaces
newer work on GitHub: if someone uploaded since, it stops and asks you to
get the latest first. `get` brings in what others uploaded to the current
branch and lists it. It only adds their checkpoints on top of yours: if
you both have new work, or your unsaved changes would be overwritten, it
stops, changes nothing and says why. Both take a recovery snapshot first,
and each asks you to sign in to GitHub once.

Sometimes you do mean to replace what is on GitHub, for example after
moving a branch back with `reset` past checkpoints you had uploaded.
`upload --replace` checks GitHub first and lists the checkpoints that
would leave GitHub's copy of the branch and the ones that would arrive.
Anyone who already has the leaving checkpoints will find their copy no
longer matches, so it says when the branch is the project's main branch.
Type the branch name to go ahead. Gitbox keeps the leaving checkpoints on
your computer and prints the commands to look at them or combine them
back. If someone uploaded after you looked, nothing is replaced: review
it again. If GitHub protects the branch, GitHub refuses and Gitbox says
so; it never works around that.

A branch is a separate work area. `new-branch` starts one and switches to
it. `switch` moves between branches; changes you have not saved come
along, so it lists them and asks first. `delete-branch` deletes a branch
on this computer only, after a yes; a branch with checkpoints no other
branch has also needs its name typed. Gitbox keeps its last checkpoint
anyway and prints the command that brings it back.

`combine` brings the checkpoints of another branch into the current one.
It lists them and asks first. Where both sides changed the same lines it
stops, records nothing, and lists the files. `conflicts FILE` shows your
version and theirs. Settle each file with `resolve --keep mine` or
`--keep theirs`, or edit it and use `--keep edited`; Gitbox refuses an
edited file that still has conflict markers in it. `finish` records the
combination once nothing conflicts; `abort` goes back to how things were
before. Both ask first, and a recovery snapshot is taken before each step.

There are three ways to undo, and each shows what it will do and asks
first. `discard` puts changed files back as they were at the last
checkpoint; new files you name are deleted, but new files Git does not
track yet are left alone unless you name them. `revert` records a new
checkpoint that undoes an earlier one, so history is kept and it is safe
for work already on GitHub; for a checkpoint that combined two branches,
it lists them and you choose the one to keep with `--parent`. `reset`
moves the branch back to an earlier checkpoint. By default your changes
stay in the files; `--soft` keeps them ready to save; `--hard` throws
unsaved changes away and needs the branch's name typed. Gitbox keeps the
checkpoint you left and prints the command that goes back. If the
checkpoints leaving the branch are already on GitHub, it says so: revert
them instead. Every undo takes a recovery snapshot first and does not run
if it cannot.

Three commands change history on your computer, for when you know you
want that. `amend` changes the last checkpoint: a new description with
`-m`, changed files added after `--`, or both. `copy` makes another
checkpoint's changes again on this branch, by the same author; like
`revert`, it needs `--parent` for a checkpoint that combined branches.
`rearrange REV` lists the checkpoints after REV, numbered from the
oldest; run it again with every number once, in the order you want:
`2 1 3` swaps the first two, `drop:2` leaves one out, `fold:3` folds one
into the one before it (keeping that one's description) and `join:3` does
the same keeping both descriptions. Each shows what will happen and asks
first. Amend and rearrange keep the branch as it was and print the
command that goes back; if the checkpoints are already on GitHub they say
so, because uploading afterwards needs `upload --replace`. Where copying
or rearranging conflicts, settle the files as for `combine`; while
rearranging, `mine` is the branch as arranged so far and `theirs` the
checkpoint being placed, and `finish` may stop again at the next one. A
checkpoint that ends up changing nothing is left out.

Whenever a branch moves away from a checkpoint (going back, deleting a
branch, amending, rearranging, replacing GitHub's copy) Gitbox keeps that
checkpoint, so nothing is lost by accident. `kept` lists them, newest
first, and says which ones hold work that no branch has; `new-branch
NAME --from ID` brings one back. They are never uploaded. When the list
grows long, `forget-kept` stops keeping the ones you name by number, the
ones older than an age (`--older-than 30d`), or all of them. It lists
them, says what cannot be brought back afterwards, and needs you to type
how many. Git may clean a forgotten checkpoint away later; Gitbox never
does that itself.

`gitbox recover upload ID` puts a snapshot on GitHub as a new branch,
`gitbox/recovery/SESSION/ID`, so the work is safe even if this computer is
not. It first shows every file that will go and every file that will
not: sensitive files such as `.env` are never uploaded. Type the snapshot
ID to go ahead. Gitbox never merges the branch and never changes one that
exists, and it keeps the snapshot on your computer. Anyone who can read
the repository on GitHub can read the branch.

**Stop everything now:** `gitbox --panic` kills every running Gitbox
session at once and removes their runtime state. Workspaces and recovery
snapshots are kept, so nothing you saved is lost. It reads no
configuration, so it works even with a broken config file.

**Leftovers after a crash:** `gitbox --cleanup` removes runtime state and
containers left by sessions whose supervisor died. Every new session does
this too.

**Time limits:** `limits.timeout_minutes` and
`limits.idle_timeout_minutes` end a session after that long, or after that
long without terminal activity (0 means no limit). Such a session exits
with status 124.

## Troubleshooting

Each entry is a line `gitbox --check` can mark `FAIL`.

- **non-root user.** Gitbox refuses to run as root. Run it as yourself.
- **runtime dir.** Gitbox keeps session state in memory: in
  `$XDG_RUNTIME_DIR/gitbox` when that is a private tmpfs, otherwise in
  `/dev/shm/gitbox-UID`. Log in through a normal session (which sets
  `XDG_RUNTIME_DIR`), or make sure `/dev/shm` is mounted.
- **unprivileged.** Your `bwrap` is setuid root. Gitbox refuses it,
  because a setuid helper is a larger attack surface; install your
  distribution's non-setuid package.
- **userns** (and the other namespace lines). Unprivileged user namespaces
  are turned off. The line says which setting. On Ubuntu 23.10 and later
  it is usually `kernel.apparmor_restrict_unprivileged_userns`: rather
  than turning that off for every program, load a profile for bwrap only:
  `gitbox --apparmor-profile | sudo tee /etc/apparmor.d/gitbox-bwrap`,
  then `sudo apparmor_parser -r /etc/apparmor.d/gitbox-bwrap`. That needs
  an administrator.
- **syscall-filter.** Gitbox's system call filter is built for amd64 and
  arm64 only; other architectures are refused.
- **cgroup-memory, cgroup-pids, cgroup-cpu, cgroup-kill.** Resource limits
  need a cgroup v2 subtree delegated to you. Gitbox starts its sessions in
  a transient `systemd-run --user` scope, which provides one on most
  desktop and server distributions when you are logged in through
  systemd. Without it (some containers, CI machines, minimal systems), the
  strict profile cannot run; use `--profile standard`, which runs and
  states that the limits are not enforced.
- **podman / docker.** Only rootless engines on this machine are used; a
  rootful or remote engine is refused, with the reason. Docker support is
  not yet tested on a real rootless Docker.
- **upstream proxy (info).** If this machine reaches the internet only
  through a proxy, set `network.upstream_proxy`; Gitbox does not read
  `HTTPS_PROXY`, so the path your credential takes is decided by your
  configuration alone.

If a session refuses to start, the message names the failed check and
exits with status 125. `-v` adds detail; `--log-file PATH` keeps a log
(off by default, created private to you, with GitHub tokens and
`Authorization` values masked).

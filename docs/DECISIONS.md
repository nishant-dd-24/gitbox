# Decisions

Each entry: decision, reason, status. "Open" means it needs Nishant's input; everything else is settled unless he changes it.

**D-001 Licence: MIT.** Chosen by Nishant 2026-12-15.

**D-002 Go standard library only.** No third-party modules. Terminal raw mode, pty, cgroups, prctl and ioctl use `syscall`. Reason: SRS §15 lists compromised upstream dependencies as a residual risk; a security tool with zero dependencies is easier to audit. Revisit only with a recorded reason and Nishant's approval for anything beyond `golang.org/x/sys`.

**D-003 Hand-written CLI parser.** `flag` does not support flags after positionals or `--docker`-style booleans mixed with `OWNER/REPO`; a ~150-line parser with table-driven tests is simpler than a dependency.

**D-004 Config format JSON** at `$XDG_CONFIG_HOME/gitbox/config.json` (default `~/.config/gitbox/config.json`). Stdlib has a JSON parser; unknown keys are rejected so typos fail loudly. Keys matching `token|secret|password|credential` are refused (SRS §9.3).

**D-005 Two security profiles: `strict` (default) and `standard`.** SRS §3.2 ties cgroups to "the strict resource-controlled profile" and §6.7 says strict mode refuses without limits, which implies a non-strict mode. `standard` relaxes only cgroup limits, must be chosen explicitly, and prints every unenforced limit at startup. No other isolation property is relaxed by any profile.

**D-006 One binary, hidden `__init` subcommand.** The running executable is bound read-only into the sandbox as `/run/gitbox/gitbox` (`/usr` is a read-only host bind, so no new file can be placed under it) and runs as the sandbox's init/verifier. Avoids shipping and version-matching a second binary.

**D-007 Workspace layout `~/gitbox/workspaces/<repo>`** as in SRS §7.1's example. Owner is recorded host-side in `~/gitbox/state/workspaces.json`; reopening `other/<repo>` with the same name is reported as a conflict. `gitbox` with no repository uses `~/gitbox/workspaces/default`.

**D-008 Sandbox gets a fresh pty, never the host tty.** Prevents TIOCSTI/TIOCLINUX injection into the host terminal and gives the supervisor a clean hang-up signal. Non-interactive runs (stdin not a tty) pass pipes through instead.

**D-009 Sandbox egress allowlist is empty by default; GitHub is reached only through the broker.** SRS §6.4 lists GitHub endpoints in the intended allowlist; in this design those endpoints are used by the host-side broker, so the untrusted sandbox does not need direct access to github.com (which would allow pushing workspace data to any account with any credentials the code finds). Package registries are added by config. Settled; reversible by config.

**D-010 Egress enforcement = network namespace with no route + host-side CONNECT proxy over a unix socket.** No slirp4netns/pasta, no iptables, no root. The namespace is the hard boundary; the proxy is the only exit and enforces the allowlist and address vetting itself (SRS §6.4 "independently enforced").

**D-011 GitHub client ID is configuration; no default is shipped yet.** *Open.* Gitbox needs a registered GitHub App (recommended: expiring user tokens, per-repository permissions) or OAuth App with device flow enabled. Nishant has to register it under his account and put its client ID in `config.json` (`auth.client_id`) or the release build. A client ID is public; no secret is used or stored.

**D-012 No remote revocation.** GitHub's revoke endpoints (`DELETE /applications/{client_id}/token`, `/grant`) require the app's client secret. A public client must not embed one. Gitbox wipes its in-memory copy and relies on token expiry (8 h for GitHub App user tokens). Cleanup reports "remote revocation: not available for public clients" instead of claiming success (SRS §16.10).

**D-013 Git through a smart-HTTP reverse proxy (broker), not a credential helper.** A credential helper must hand the token to `git` inside the sandbox, which SRS §6.5 forbids. The broker adds `Authorization` host-side and only for the one authorised repository.

**D-014 Development copy lives in `/home/user/gitbox` on the build host and is mirrored to `/mnt/project-files/gitbox/repo`.** The shared project folder is an rclone mount on which `git init` fails, so the mirror holds a plain copy of the tree plus a `gitbox.bundle` of full history.

**D-015 Fallback rule.** A fallback may change *how* a requirement is met (e.g. cgroup via current scope or via `systemd-run --user --scope`; runtime dir under `$XDG_RUNTIME_DIR` or `/dev/shm`) but never *whether* it is met. Explicit `--docker`/`--podman`/`--backend NAME` never switches backend. Rootful Docker/Podman is never used.

**D-016 Reading of "emergency protocols".** `gitbox --panic`: immediately kill every running Gitbox session of the invoking user (supervisors, sandboxes, cgroups) and remove all Gitbox runtime state (sockets, generated files, session metadata). It never touches workspaces or anything outside Gitbox's own runtime/state directories, and never needs root. Plus configurable session and idle timeouts. This changes nothing about what is deleted beyond what normal cleanup already deletes, so no confirmation is required.

**D-017 Phase numbering after v0.1.** SRS §14 Phase 6 (alternative backends) stays Phase 6; SRS Phase 7 (release and hardening) is split into Phases 7–11 in the order Nishant set: hardening, fallbacks, failure handling, emergency protocols, ease of use (bootstrap, signed releases, docs).

**D-018 Release signing with SSH signatures (`ssh-keygen -Y sign/verify`).** OpenSSH is present on every target host, so the bootstrap can verify without installing anything. *Open:* the signing key must be generated and held by Nishant; the repository ships only the public key.

**D-019 Atomic commits.** Requested by Nishant. Each commit is one self-contained change (code + its tests + its doc update) that builds and passes `make check` on its own; conventional-style messages (`feat(pkg):`, `fix(pkg):`, `test(pkg):`, `docs:`); no WIP commits; pushed commits are never rewritten.

## UX and Git workflow addendum (docs/UX-Git-Workflow-Addendum-v0.1.md)

**D-020 Placement of the addendum.** It belongs to the "ease of use" stage of Nishant's post-v0.1 order, so it does not delay v0.1, Docker/Podman, hardening, fallbacks, failure handling or emergency protocols. It becomes Phases 12–17 after Phase 11. Two exceptions: the v0.1 layout reserves the recovery store now (D-021), and recovery items that are failure handling or emergency behaviour (snapshot before cleanup, `--panic` keeping recovery data) are built in Phases 9–10 once Phase 12's store exists, or noted there as dependencies.

**D-021 Recovery store layout, reserved in v0.1.** Recovery data lives host-side in `~/gitbox/state/recovery/<repo>/<session-id>/<snapshot-id>/`, beside `workspaces.json`, never mounted into a sandbox, 0700. Session IDs are 64-bit random and also name recovery branches (`gitbox/recovery/<session-id>`). A snapshot is written into `<snapshot-id>.tmp/`, every file and a `manifest.json` (paths, sizes, SHA-256, session id, base commit, timestamps) are fsynced, then the directory is renamed and the parent fsynced; a snapshot without a valid manifest, or whose files do not match it, is reported as incomplete or corrupt and is never used to overwrite anything. The session lifecycle needs no rework for this: the cleanup sequence already terminates the sandbox before anything else touches the workspace (addendum 6.4 order), and recovery becomes a cleanup step between "terminate sandbox" and "release workspace lock". Note: uncommitted work in `/workspace` already survives sandbox destruction because the workspace is a persistent host directory (SRS §7); snapshots add independent copies and the "outstanding work" notice.

**D-022 Git operations never run on the host against the workspace.** Repository content is untrusted: host `git` would honour repository config such as `core.fsmonitor`, hooks and filters, which execute code. Every Git operation the TUI or GUI offers runs inside a sandbox (the session's, or a short-lived one with the same verification), with network only through the broker. The host side receives structured, validated output only. Snapshots copy files host-side without following symlinks and skipping special files; the list of files to include (tracked changes plus untracked files not ignored) comes from `git ls-files -z` run inside the sandbox and is validated on the host (paths must stay inside the workspace).

**D-023 No automatic remote upload of recovery data.** Addendum 6.4 step 6 conflicts with 6.2, 6.6 and 10.4 (never upload unreviewed snapshots). Resolved conservatively: `recovery.automatic_remote_upload` defaults to `false`; a recovery branch is pushed only after the user has reviewed the snapshot's file list and diff and confirmed, the push never overwrites an existing branch (creation-only ref update), and recovery branches are never merged automatically. If the user explicitly turns automatic upload on, it still only uploads snapshots that pass the sensitive-file filter and never replaces a branch.

**D-024 Experience level is presentation only.** `ui.experience` (beginner, advanced, expert) changes which operations are shown and how they are explained. It is not read by the security code: profiles, backend selection, verification and isolation never depend on it, and expert mode does not disable any restriction (addendum §2.3, §3). A test enforces that changing the level leaves the computed profile requirements unchanged.

**D-025 Configuration stays JSON.** The addendum's YAML is illustrative. Its keys are added to `config.json` as `ui`, `git` and `recovery` sections with the same names and validation; security keys stay where they are. The existing refusal of credential-like keys applies to the new sections.

**D-026 Interfaces: TUI first, stdlib only; GUI with GTK4 as a separate module.** The TUI needs no display server and is built on the standard library (the `pty` package already handles raw mode and window size; drawing uses ANSI sequences), keeping D-002. The GUI uses GTK, Nishant's choice (2026-12-15), as GTK4 through the gotk4 bindings (`github.com/diamondburned/gotk4`): the maintained, generated binding for GTK4 in Go. It requires cgo and the GTK4 libraries, so it lives in its own Go module (`gui/`, binary `gitbox-gui`) and the core module stays free of cgo and third-party code. The GUI holds no security logic: it drives the core through a JSON interface of the `gitbox` binary, so every guarantee is enforced in one place.

**D-027 External editors.** Terminal editors (Neovim, Vim, any configured terminal editor) run inside the sandbox on its pty. A host GUI editor (VS Code, IntelliJ) opening the workspace directly would run repository-controlled code outside the sandbox (tasks, extensions, build scripts), which the SRS isolation forbids. *Open:* GUI editors are not offered until a design keeps their code execution inside the sandbox (for example a remote-development server running in the sandbox, reached only through a supervisor socket); this will be put to Nishant before Phase 17 starts.

## UI design rules (docs/UI-DESIGN-RULES.md)

**D-028 The UI design rules apply to the TUI and the GTK4 GUI, adapted where they are written for the web.** Nishant's rules (2026-12-15) bind every UI task. Adaptations, each the closest equivalent of the web rule:
- *Design brief.* The rules ask for `DESIGN.md`; that name is taken by the technical design, so the brief is `docs/ui/DESIGN.md`. It is written and committed before the first UI code (Phases 15 and 16).
- *Tokens.* GUI: one GTK4 CSS file (`gui/theme/tokens.css`) using `@define-color` for colours and CSS custom values for spacing, radius and font families/sizes; widget code and other stylesheets reference tokens only. TUI: one Go module of tokens (`internal/tui/theme`) defining colour roles (with 256-colour and 16-colour fallbacks and a no-colour mode honouring `NO_COLOR`), spacing in cells, and text attributes; widgets take roles, never escape codes. A test greps for raw colours, sizes and font names outside the token files (section 5.3).
- *Responsive from 360px.* GUI: usable from a 360 px wide window, with deliberate narrow and wide layouts and no hidden core functions. TUI: designed for 80×24 as the minimum, with deliberate layouts at 80×24, 120×40 and 200×60; below 80×24 the TUI says it needs a larger terminal and how to fix it.
- *Screenshots at 360/768/1440 px.* GUI: rendered headless (GTK4 Broadway backend or a virtual X/Wayland display) at 360, 768 and 1440 px and read. TUI: captured through a pty at 80×24, 120×40 and 200×60 into text and an ANSI-rendered image and read. Anything that cannot be rendered on the build host is marked UNVERIFIED.
- *Semantic HTML, alt text.* GUI: GTK accessible roles and labels on every control, mnemonic labels on inputs, keyboard navigation and visible focus. TUI: every action reachable by keyboard with the key shown, a visible focus marker that does not rely on colour alone.
- *Hover.* GUI: implemented. TUI: does not apply (no pointer hover in a terminal); mouse support, if any, is optional.
- *Fonts, font pairing, line length 45–75ch, tabular numerals.* GUI: applies (pairing chosen in the brief). TUI: does not apply to typefaces; the terminal's font is the user's. The TUI uses weight (bold/normal/dim) and spacing for hierarchy, wraps prose at 72 columns, and right-aligns numbers in columns.
- *Radius, shadow, glass, gradients.* GUI: applies. TUI: does not apply (character cells); box-drawing borders count as "containers" and follow the surface rules (only for grouping or interactivity).
- *Motion and prefers-reduced-motion.* GUI: at most one transition per view, 150–300 ms ease-out, disabled when GTK's `gtk-enable-animations` is off. TUI: no animation; progress is shown as text with a determinate value where one exists.
- *Loading as a skeleton.* GUI: applies. TUI: a placeholder layout with the final structure and a text state ("Reading repository status…"), not a spinner alone.
- *Realism (INR, DD/MM/YYYY, RTL).* Dates and numbers are formatted from the user's locale settings, with tests that use DD/MM/YYYY and Indian digit grouping; test content uses long repository and branch names, 0/1/many items and 500-character commit messages. RTL text in file names and commit messages must not break layout; full RTL interface mirroring is UNVERIFIED for the TUI because terminals handle bidirectional text inconsistently.

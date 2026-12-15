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

# Gitbox build plan

Phases follow SRS §14 and §17, then the post-v0.1 order Nishant set on 2026-12-15:
Docker/Podman → hardening → fallbacks → failure handling → emergency protocols → ease of use.
The UX and Git workflow addendum (`UX-Git-Workflow-Addendum-v0.1.md`) is part of ease of use: Phases 12–17 (D-020).

Status: `todo`, `wip`, `done`, `done (UNVERIFIED: …)` where a property could not be exercised on the build host. Each task is one commit; each phase ends with a review recorded in PROGRESS.md.

## Phase 0 — Research and threat modeling
| ID | Task | Status |
|----|------|--------|
| 0.1 | Save SRS verbatim | done |
| 0.2 | Validate bwrap features on Ubuntu 24.04 (userns, `--disable-userns`, `--size`, `--info-fd`, caps, NoNewPrivs) | done |
| 0.3 | Threat model | done |
| 0.4 | Technical design (TDD) | done |
| 0.5 | Plan, decisions, progress log, licence, README skeleton | done |

## Phase 1 — CLI and host preflight
| ID | Task | Status |
|----|------|--------|
| 1.1 | Go module, `cmd/gitbox`, version stamping, Makefile, CI-ready `make check` | done |
| 1.2 | `logx` redacting logger | done |
| 1.3 | CLI parser: `[flags] [OWNER/REPO] [-- cmd…]`, `--docker`, `--podman`, `--backend`, `--check`, `--version`, `--verbose`, `--help`, `--destroy`, `--profile`, `--cleanup` | done |
| 1.4 | Config file (JSON), defaults from SRS §6.7, validation, credential-key refusal | done |
| 1.5 | Security profiles (`strict`, `standard`) and requirement evaluation | done |
| 1.6 | Host probes: kernel, arch, namespaces (via bwrap probe), AppArmor userns restriction, bwrap version/setuid, cgroup v2 delegation, runtime dir | done |
| 1.7 | `gitbox --check` report with per-profile verdict and exit codes | done |
| 1.R | Phase 1 review | done |

## Phase 2 — Bubblewrap MVP
| ID | Task | Status |
|----|------|--------|
| 2.1 | Backend interface, registry, selection (explicit never substitutes) — pulled into Phase 1 for `--check` | done |
| 2.2 | Workspace manager: id validation, path safety, ownership, metadata, conflict detection | done |
| 2.3 | Runtime dir (memory-backed, 0700, fs-type check) and generated `/etc` | done |
| 2.4 | bwrap argument builder (layout §5 of DESIGN) | done |
| 2.5 | `__init`: control pipes, in-sandbox verifier, shell launch | done |
| 2.6 | Host-side verifier (namespace inode comparison) | done |
| 2.7 | Run shell / command end to end; integration tests as unprivileged user | done |
| 2.8 | Adversarial conformance suite v1 (fs, sock, env, proc, priv) | done |
| 2.R | Phase 2 review | done |

## Phase 3 — Lifecycle supervision
| ID | Task | Status |
|----|------|--------|
| 3.1 | Session state machine with validated transitions | done |
| 3.2 | pty allocation, raw mode, resize, relay | done |
| 3.3 | Signal handling (HUP/INT/TERM), terminal-closure detection | done |
| 3.4 | Cleanup orchestration with verified steps and explicit failure report | done |
| 3.5 | Stale-session sweep and `--cleanup` | done |
| 3.6 | Conformance: detached processes, terminal closure, supervisor SIGKILL | done |
| 3.R | Phase 3 review | done |

## Phase 4 — Network and resource controls
| ID | Task | Status |
|----|------|--------|
| 4.1 | Egress proxy with allowlist and address vetting | done |
| 4.2 | In-sandbox shims and proxy env; network verification | done |
| 4.3 | cgroup v2: discovery, systemd-run delegation, limits, CLONE_INTO_CGROUP, cgroup.kill | done |
| 4.4 | tmpfs sizes, RLIMIT_NOFILE, execution timeout | done |
| 4.5 | Conformance: net-*, res-* | done |
| 4.R | Phase 4 review; gate for Phase 5 | done |

## Phase 5 — Authentication
| ID | Task | Status |
|----|------|--------|
| 5.1 | Device-flow client (cancel, slow_down, expiry, denial) | done |
| 5.2 | In-memory token store, wipe, non-dumpable supervisor | done |
| 5.3 | Git smart-HTTP broker with strict request filter | done |
| 5.4 | Clone/reopen through broker, remote rewrite | done |
| 5.5 | Conformance: cred-*, git-hooks; fake-GitHub integration test | done |
| 5.R | Phase 5 review | done |

v0.1.0 = Phases 0–5 (SRS §13, §17).

## Phase 6 — Docker and Podman
| ID | Task | Status |
|----|------|--------|
| 6.1 | Shared container backend: rootless detection, refuse rootful | done |
| 6.2 | `docker run`/`podman run` argument builder (ro root, cap-drop ALL, no-new-privileges, limits, `--network none`, tmpfs, explicit mounts, `--rm`) | done |
| 6.3 | Pinned image requirement (digest), runtime image Containerfile | done |
| 6.4 | Same conformance suite against container backends | done (Podman in CI; Docker UNVERIFIED) |
| 6.R | Phase 6 review | done |

## Phase 7 — Hardening
| ID | Task | Status |
|----|------|--------|
| 7.1 | seccomp denylist (classic BPF, amd64 and arm64), installed by `__init` in both backends and verified (D-035) | done |
| 7.2 | Optional `mlock` of token buffer (done in Phase 5); RLIMIT_CORE=0 for supervisor and sandbox, verified (D-036) | done |
| 7.3 | Broker request size and rate limits; proxy connection limits | todo |
| 7.4 | Review of every host-side input parser | todo |

## Phase 8 — Fallbacks (never weakening; see D-015)
| ID | Task | Status |
|----|------|--------|
| 8.1 | `--backend auto` explains each rejected backend | todo |
| 8.2 | cgroup delegation fallbacks: current cgroup → systemd-run scope → refuse (strict) | todo |
| 8.3 | Runtime dir fallbacks: XDG_RUNTIME_DIR → /dev/shm → refuse | todo |
| 8.4 | Upstream HTTP proxy support for egress and broker (corporate/lab networks) | todo |

## Phase 9 — Failure handling
| ID | Task | Status |
|----|------|--------|
| 9.1 | Error taxonomy with stable exit codes | todo |
| 9.2 | Broker/proxy crash detection ends the session | todo |
| 9.3 | Cleanup retries with bounded time; partial-cleanup report | todo |

## Phase 10 — Emergency protocols (reading in D-016)
| ID | Task | Status |
|----|------|--------|
| 10.1 | `gitbox --panic`: kill every Gitbox session of this user, wipe all runtime state, keep workspaces | todo |
| 10.2 | Session timeout and idle timeout | todo |

## Phase 11 — Ease of use and release
| ID | Task | Status |
|----|------|--------|
| 11.1 | Bootstrap `install.sh` with checksum + signature verification | todo |
| 11.2 | Release workflow (build matrix, SHA256SUMS, signing) | todo |
| 11.3 | User guide, troubleshooting by `--check` finding | todo |
| 11.4 | `gitbox --list` workspaces | todo |

## Phase 12 — Recovery store (addendum §6, §10; D-021, D-023)
| ID | Task | Status |
|----|------|--------|
| 12.1 | Recovery store: layout, permissions, atomic snapshot write (tmp + fsync + rename), manifest with SHA-256 | todo |
| 12.2 | Integrity check: incomplete/corrupt snapshots detected and never used to overwrite | todo |
| 12.3 | Snapshot content: file list from `git ls-files -z` in the sandbox, host-side validation, no symlink following, size limits, sensitive-file filter | todo |
| 12.4 | Snapshots at session end (normal and unexpected) as a cleanup step after sandbox termination | todo |
| 12.5 | Periodic snapshots (`recovery.snapshot_interval`), crash/power-loss safe | todo |
| 12.6 | Outstanding-recovery notice on open; restore, review, compare, discard (with confirmation) | todo |
| 12.7 | Recovery branches `gitbox/recovery/<session-id>` via the broker: creation-only, after review, never merged | todo |
| 12.8 | Tests: kill -9 supervisor mid-snapshot, truncated files, duplicate cleanup, failed upload keeps local data | todo |

## Phase 13 — Safe Git operations engine (addendum §5, §7, §10; D-022)
| ID | Task | Status |
|----|------|--------|
| 13.1 | Git runner inside a verified sandbox with structured, validated output | todo |
| 13.2 | Status, diff, log, branches (local/remote), ahead/behind | todo |
| 13.3 | Checkpoint (commit) with file selection and preview | todo |
| 13.4 | Upload (push) and get latest (pull) with previews, conflict detection, auth-expiry handling, no silent history change | todo |
| 13.5 | Branch create/switch/delete with uncommitted-change warnings | todo |
| 13.6 | Merge and guided conflict resolution | todo |
| 13.7 | Undo, revert (incl. merge commits), reset soft/mixed/hard with recovery checkpoint first; block when no checkpoint is possible | todo |
| 13.8 | Force push: with-lease preferred, displaced commits shown, protected workflow per level, respects server protection | todo |
| 13.9 | Amend, cherry-pick, interactive rebase (advanced/expert) | todo |

## Phase 14 — Experience levels, explanations, activity history (addendum §2, §3, §8, §9, §11; D-024, D-025)
| ID | Task | Status |
|----|------|--------|
| 14.1 | `ui`, `git`, `recovery` config sections with validation; setup-time level choice, changeable later | todo |
| 14.2 | Operation availability matrix (addendum 7.1) and progressive disclosure | todo |
| 14.3 | Plain-language explanations with optional technical details | todo |
| 14.4 | Activity history (persistent, local; reversible flag never overstated) | todo |
| 14.5 | Test: experience level never changes security requirements | todo |

## Phase 15 — TUI, Bubbletea (addendum §4.1, §4.3; D-031; UI rules D-028)
The design brief is Nishant's `docs/ui/DESIGN.md`. Every UI task follows it and `UI-DESIGN-RULES.md` as adapted for terminals in D-028, including its verification steps.
| ID | Task | Status |
|----|------|--------|
| 15.0 | TUI token module mapping `docs/ui/DESIGN.md` tokens to colour roles (256/16-colour and `NO_COLOR` fallbacks), before any UI code | todo |
| 15.1 | Bubbletea app skeleton (screens, lists, prompts, resize); record each dependency in DECISIONS | todo |
| 15.2 | Preflight and device-auth gates; workbench: file changes and diff viewer | todo |
| 15.3 | Checkpoint, upload, get latest, branches, activity | todo |
| 15.4 | Recovery notices and actions; destructive-operation confirmations | todo |
| 15.5 | Inspector, session teardown ledger, diagnostics (expert) | todo |
| 15.6 | UI rules verification: pty captures at 80×24/120×40/200×60, bans audit, token grep, extreme content | todo |

## Phase 16 — GUI, embedded local web UI (addendum §4.2; D-031, D-032; spec `docs/ui/DESIGN.md`)
Every UI task follows `docs/ui/DESIGN.md` and `UI-DESIGN-RULES.md` as written, including the section 6 checklist.
| ID | Task | Status |
|----|------|--------|
| 16.0 | `tokens.css` copied from the spec, IBM Plex fonts embedded with licence, before any component | todo |
| 16.1 | Local server per D-032: `127.0.0.1:0` default, `--ui-port` fails closed if occupied, URL with one-time token printed, `xdg-open` when `DISPLAY`/`WAYLAND_DISPLAY` set unless `--no-open` | todo |
| 16.1a | `/auth` single-use token → `HttpOnly; SameSite=Strict` cookie and 302 to `/`; replay/expiry gets a plain error; Host/Origin checks; no CORS; token never logged; tests for each | todo |
| 16.2 | Conformance test: UI port unreachable from inside the sandbox, directly and via the egress proxy | todo |
| 16.3 | Views A–F of the spec (preflight, device auth with QR, workbench, activity, inspector, teardown) and the disclosure matrix | todo |
| 16.4 | Verification: screenshots at 360/768/1440 px, bans audit, token grep, extremes, keyboard/focus/landmarks/contrast | todo |

## Phase 17 — External editors (addendum §4.4; D-027)
| ID | Task | Status |
|----|------|--------|
| 17.1 | Configured terminal editor launched inside the sandbox | todo |
| 17.2 | GUI editors: design that keeps their code execution in the sandbox (ask Nishant first) | todo |

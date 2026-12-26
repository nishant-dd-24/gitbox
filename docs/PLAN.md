# Gitbox build plan

Phases follow SRS §14 and §17, then the post-v0.1 order Nishant set on 2026-12-15:
Docker/Podman → hardening → fallbacks → failure handling → emergency protocols → ease of use.
The UX and Git workflow addendum (`UX-Git-Workflow-Addendum-v0.1.md`) is part of ease of use: Phases 12–17 (D-020).

Status: `todo`, `wip`, `done`, `moved` (see the decision named), `done (UNVERIFIED: …)` where a property could not be exercised on the build host. Each task is one commit; each phase ends with a review recorded in PROGRESS.md.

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
| 6.5 | Backend lifecycle in the `Backend` interface (prepare, start, verify, terminate, cleanup); no backend type switch in the CLI or session manager; `session.json` records the backend (D-037) | done |
| 6.6 | One conformance suite parametrised by backend, run in CI for every backend present (D-037) | done |

## Phase 7 — Hardening
| ID | Task | Status |
|----|------|--------|
| 7.1 | seccomp denylist (classic BPF, amd64 and arm64), installed by `__init` in both backends and verified (D-035) | done |
| 7.2 | Optional `mlock` of token buffer (done in Phase 5); RLIMIT_CORE=0 for supervisor and sandbox, verified (D-036) | done |
| 7.3 | Broker request size and rate limits; proxy connection limits | done (`internal/ratelimit`; broker 60 then 5/s, egress 100 then 20/s, idle tunnels closed after 10 min) |
| 7.4 | Review of every host-side input parser | done (docs/PARSER_REVIEW.md; two findings fixed, two new fuzzers) |
| 7.1a | Filter extended to the agreed baseline; `ptrace` off unless `--allow-debugging`; filter hash in facts; every denied call tried by the conformance suite (D-038) | done |
| 7.5 | Broker push policy by ref, one-use grants from Gitbox's own interface, fuzzed parser; no non-fast-forward claim until designed and tested (D-039) | done (grants API; the screen that issues a grant comes with 13.8/15/16) |
| 7.6 | GitHub App sign-in with `repository_id`-bound tokens, real expiry in messages; OAuth device flow kept as a supported fallback (D-040) | done; verified against real GitHub on 24 Dec (19.20) |
| 7.7 | AppArmor: exact per-binary profile in the `--check` finding; CI job with the restriction on (D-041) | done |
| 7.8 | `internal/textsafe` for all sandbox-derived text, with hostile-string tests (D-042) | done (the TUI and web UI use it when they exist) |
| 7.9 | git version floor 2.50.1, warned about; no recursive submodules on clone (D-043) | done: clone never fetches submodules; an older git is warned about, not refused (Nishant's choice, D-043) |
| 7.10 | Install scripts off in `strict`, per-session flag shown in status, docs on what the allowlist does not prevent (D-044) | done (npm, pnpm, Yarn 1 checked with real package managers; Yarn 2+ UNVERIFIED; the status screen shows it when 13.x exists) |

## Phase 8 — Fallbacks (never weakening; see D-015)
| ID | Task | Status |
|----|------|--------|
| 8.1 | `--backend auto` explains each rejected backend | done (on failure as before; on success, `Selected.Explain` at session start and in `--check`) |
| 8.2 | cgroup delegation fallbacks: current cgroup → systemd-run scope → refuse (strict) | done (a scope that will not start now takes the same path as no scope; failure path checked here, success path runs in CI's integration step) |
| 8.3 | Runtime dir fallbacks: XDG_RUNTIME_DIR → /dev/shm → refuse | done |
| 8.4 | Upstream HTTP proxy support for egress and broker (corporate/lab networks) | done (built in Phase 4/5, D-029, D-033; now `--check` names it and warns when the shell sets proxy variables Gitbox ignores; proxies that need a password not supported) |

## Phase 9 — Failure handling (recovery core included, D-045)
| ID | Task | Status |
|----|------|--------|
| 9.1 | Error taxonomy with stable exit codes | done (D-050; 125 for Gitbox, 126/127 for the command, values fixed by a unit test) |
| 9.2 | Broker/proxy crash detection ends the session | done (a stopped listener or a panicking handler ends the session with 125 and the reason; unit tests for both, integration test for the proxy) |
| 9.3 | Cleanup retries with bounded time; partial-cleanup report | done (3 tries 200 ms apart, 20 s per step, 60 s for retries in all; report lists every step) |
| 9.4 | Recovery store: content-addressed blobs, manifests, permissions, atomic snapshot write (D-021, D-046; was 12.1) | done (`internal/recovery`; per-workspace blobs, GC under the workspace lock) |
| 9.5 | Integrity check: incomplete or corrupt snapshots detected and never used to overwrite (was 12.2) | done (strict manifest parsing and limits, blobs verified on every read; restore uses only verified snapshots, 9.12) |
| 9.6 | Snapshot content: file list from `git ls-files -z` in a sandbox, host-side validation, no symlink following, size limits, sensitive-file filter (was 12.3) | done |
| 9.7 | Snapshots at session end, normal and unexpected, after the sandbox is terminated (was 12.4) | done for every end the supervisor survives; a killed supervisor is 9.10–9.11 |
| 9.8 | Periodic snapshots, skipped when unchanged, crash and power-loss safe (was 12.5) | done |
| 9.9 | Tests: each failure case (normal exit, terminal closure, sandbox crash, supervisor killed, power loss, failed upload) (was 12.8) | done, except power loss (UNVERIFIED: unit tests cover a snapshot or journal record cut short, not a real power cut); "failed upload" is tested as a failed push, since uploading snapshots is not built (auto-upload stays off, UX addendum) |
| 9.10 | Append-only session journal | done (flock liveness, CRC-checked records, fsync per append; SIGKILL of the supervisor leaves an interrupted journal, integration-tested) |
| 9.11 | Reconciliation of interrupted sessions on the next start | done (snapshot before the new sandbox starts, user told, journal resolved only when the work is kept; integration-tested after SIGKILL of a real supervisor) |
| 9.12 | `gitbox recover` with list, show, restore and discard | done (restore only from a verified snapshot, into a new directory; discard asks for the id; unit-tested, also as the non-root user) |

## Phase 10 — Emergency protocols (reading in D-016)
| ID | Task | Status |
|----|------|--------|
| 10.1 | `gitbox --panic`: kill every Gitbox session of this user, wipe all runtime state, keep workspaces | done (pidfd with start-time and owner check; integration-tested with two live sessions on a private runtime base; journals and workspaces kept) |
| 10.2 | Session timeout and idle timeout | done (built with the lifecycle, DESIGN §7 "Time limits"; unit-tested with short limits; whole-minute limits are not run end to end) |

## Phase 11 — Ease of use and release
| ID | Task | Status |
|----|------|--------|
| 11.1 | Bootstrap `install.sh` with checksum + signature verification (D-051) | done; signing key pending (Nishant) |
| 11.2 | Release workflow (build matrix, SHA256SUMS, signing; D-051, docs/RELEASING.md) | done; first tag and key pending (Nishant) |
| 11.3 | User guide, troubleshooting by `--check` finding (docs/USER-GUIDE.md, docs/INSTALL.md) | done |
| 11.4 | `gitbox --list` workspaces (and `--destroy` wired to the CLI) | done |

## Phase 12 — Recovery store (addendum §6, §10; D-021, D-023)
| ID | Task | Status |
|----|------|--------|
| 12.1 | Moved to Phase 9 (D-045) | moved |
| 12.2 | Moved to Phase 9 (D-045) | moved |
| 12.3 | Moved to Phase 9 (D-045) | moved |
| 12.4 | Moved to Phase 9 (D-045) | moved |
| 12.5 | Moved to Phase 9 (D-045) | moved |
| 12.6 | Outstanding-recovery notice on open; restore, review, compare, discard (with confirmation) | done in the CLI (notice 9.11, `recover show/diff/restore/discard`); screens with 15.4 and 16.3 |
| 12.7 | Recovery branches `gitbox/recovery/<session-id>` via the broker: creation-only, after review, never merged | done in the CLI (`gitbox recover upload`, D-052: `gitbox/recovery/<session-id>/<snapshot-id>`); screens with 15.4 and 16.3 |
| 12.8 | Moved to Phase 9 (D-045) | moved |

## Phase 13 — Safe Git operations engine (addendum §5, §7, §10; D-022)
| ID | Task | Status |
|----|------|--------|
| 13.0 | `internal/app`: the only home of operations, preconditions, snapshot-before-action, confirmation data and error translation; the user journeys written down as acceptance tests (D-047) | done (reads and checkpoint; more operations join as they are built) |
| 13.1 | Git runner inside a verified sandbox with structured, validated output | done |
| 13.2 | Status, diff, log, branches (local/remote), ahead/behind | done |
| 13.3 | Checkpoint (commit) with file selection and preview | done |
| 13.4 | Upload (push) and get latest (pull) with previews, conflict detection, auth-expiry handling, no silent history change | done (D-054) |
| 13.5 | Branch create/switch/delete with uncommitted-change warnings | done (D-055) |
| 13.6 | Merge and guided conflict resolution | done (D-056) |
| 13.7 | Undo, revert (incl. merge commits), reset soft/mixed/hard with recovery checkpoint first; block when no checkpoint is possible | done (D-057) |
| 13.8 | Force push: with-lease preferred, displaced commits shown, protected workflow per level, respects server protection | done (D-058; the level only places the action, Phase 14) |
| 13.9 | Amend, cherry-pick, interactive rebase (advanced/expert) | done (D-059; rearranging covers the branch's own checkpoints; the level only places them, Phase 14) |
| 13.10 | Plain explanation when a build fails because install scripts were skipped, with the per-session toggle (D-044) | done (after the session; a narrow list of signs, D-044) |

## Phase 14 — Experience levels, explanations, activity history (addendum §2, §3, §8, §9, §11; D-024, D-025)
| ID | Task | Status |
|----|------|--------|
| 14.1 | `ui`, `git`, `recovery` config sections with validation; setup-time level choice, changeable later (D-060) | done |
| 14.2 | Operation availability matrix (addendum 7.1); disclosure per screen ("More options", remembered) and a command palette; levels set defaults only (D-048). Data, memory and search done (D-061); drawn in 15 and 16 | done |
| 14.3 | Plain-language explanations with optional technical details (D-062) | done |
| 14.4 | Activity history (persistent, local; reversible flag never overstated) | done (D-063) |
| 14.5 | Test: experience level never changes security requirements | done |
| 14.6 | Kept checkpoints: list them, and forget the ones chosen (D-064); the pruning D-055, D-057, D-058 and D-059 left for this phase | done |

## Phase 15 — TUI, Bubbletea (addendum §4.1, §4.3; D-031; UI rules D-028)
The design brief is Nishant's `docs/ui/DESIGN.md`. Every UI task follows it and `UI-DESIGN-RULES.md` as adapted for terminals in D-028, including its verification steps.
| ID | Task | Status |
|----|------|--------|
| 15.0 | TUI token module mapping `docs/ui/DESIGN.md` tokens to colour roles (256/16-colour and `NO_COLOR` fallbacks), before any UI code (D-066) | done |
| 15.1 | Bubbletea app skeleton (screens, lists, prompts, resize), started by `gitbox ui`; dependencies recorded in D-065 | done (screens are filled in by 15.2–15.5) |
| 15.2 | Preflight and device-auth gates; workbench: file changes and diff viewer | done (preflight gate and diff viewer; the sign-in gate moves to 15.3, where upload and get latest first need it) |
| 15.3 | Checkpoint, upload, get latest, branches, activity; the device sign-in gate | done (deleting a branch comes with the confirmations in 15.4) |
| 15.4 | Recovery notices and actions; destructive-operation confirmations | done (look, restore into a new folder, discard; discard changes and delete a branch. Comparing a snapshot, uploading it to a recovery branch, and reset, replace and rearrange stay on the command line, where each already asks) |
| 15.5 | Inspector, session teardown ledger, diagnostics (expert) | done (beginners see a summary and `t` for the details) |
| 15.6 | UI rules verification: pty captures at 80×24/120×40/200×60, bans audit, token grep, extreme content | done (frames from the model's own drawing; the real binary checked at each size) |

## Phase 16 — GUI, embedded local web UI (addendum §4.2; D-031, D-032, D-049; spec `docs/ui/DESIGN.md`)
Starts after the TUI passes the user journeys of 13.0 (D-047).
Every UI task follows `docs/ui/DESIGN.md` and `UI-DESIGN-RULES.md` as written, including the section 6 checklist.
| ID | Task | Status |
|----|------|--------|
| 16.0 | `tokens.css` copied from the spec, IBM Plex fonts embedded with licence, before any component (D-067) | done |
| 16.1 | Local server per D-032 and D-068: `127.0.0.1:0` default, `--ui-port` fails closed if occupied, a 0600 `launch.html` holding the one-time token (never on a command line or in a URL), only its path printed, printed short code as fallback (D-049), `xdg-open` on the file when `DISPLAY`/`WAYLAND_DISPLAY` is set unless `--no-open`; `gitbox ui --web` | done |
| 16.1a | `/auth` single-use token or code → `HttpOnly; SameSite=Strict` cookie, then a same-origin page to `/` (D-068, not a 302); replay/expiry/wrong code refused; exact Host; Origin and CSRF header on changes; `Sec-Fetch-Site` on reads; CSP; port-qualified random cookie name; idle expiry; no CORS; nothing logged; tests for each. No WebSocket (D-067: Server-Sent Events) | done |
| 16.2 | Conformance test: UI port unreachable from inside the sandbox, directly and via the egress proxy | done |
| 16.3 | Views A–F of the spec (preflight, device sign-in without the QR code per P-ADR-12, workbench, activity, inspector, ending) and the disclosure matrix (D-069) | done: checked by the page harness (`internal/web/testdata/pagecheck.mjs`) and end to end through real sandboxes |
| 16.4 | Verification: screenshots at 360/768/1440 px, bans audit, token grep, extremes, keyboard/focus/landmarks/contrast | done except the screenshots: no browser can run here (see PROGRESS 16.4) |

## Phase 17 — External editors (addendum §4.4; D-027)
| ID | Task | Status |
|----|------|--------|
| 17.1 | Configured terminal editor launched inside the sandbox | done: `gitbox edit`, `e` in the TUI, the command on the web page (D-070) |
| 17.2 | GUI editors: closed, terminal editors only (Nishant, Dec 16; D-070) | done |

## Phase 18 — Trusted Mode (docs/Trusted-Mode-Addendum.md; design docs/TRUSTED-MODE.md; D-071 to D-077)
Research and design first (addendum §12). No build task starts before Nishant has reviewed the credential-broker design (D-073).
| ID | Task | Status |
|----|------|--------|
| 18.0 | Save the addendum; map it onto the code (one Git service, explicit remotes, per-step sign-in) | done |
| 18.1 | Research §12 items 1–6 and write the design and ADRs D-071 to D-077, with the transfer-repository prototype | done |
| 18.2 | Nishant reviews the broker design (D-073) and answers: default mode, remote revocation, local steps native | done: "Build as proposed" (16 Dec) |
| 18.3 | Prove the broker boundary first: transfer repository, network step sandbox with only the transfer repository and native objects, tests that a hostile `core.alternateRefsCommand`, hook, `credential.helper`, `sshCommand`, `ext::` remote, fsmonitor and filter in the native repository never run during a network step and never see the token | done: transfer repository, helper, sandboxed step; tested on bwrap against a hostile repository with a fake GitHub |
| 18.4 | `--mode` parsing and validation, refusals, no fallback, mode in session.json, journal, `--status` (D-071) | done 16 Dec: parsing and refusals for a session, ui, git, activity and recover list; a Trusted command stops as not built until 18.6, never falling back; mode in session.json, the journal and `--list` (there is no `--status` command; `--list` takes its place) |
| 18.5 | Native repository registry, opening checks, origin mapping and confirmation, Gitbox lock, Git lock-file refusals (D-074) | done 16 Dec (the confirmation question itself is asked by the session start, 18.10) |
| 18.6 | Native runner for local steps; `internal/app` unchanged; the shared Git conformance suite runs in both modes (acceptance 12) | done 16 Dec: every app journey runs through `__gitop --native` under `make integration`; their network steps use the in-process helper until 18.7 |
| 18.7 | Upload, fetch, get latest and recovery upload through the transfer repository (D-073) | done 16 Dec: `trusted.Network` stages a push with the user's own git (pre-push hooks run on this computer), seeds and collects remote-tracking branches, and every app journey's network step goes through it; `session.NetworkSteps` runs it through real sandboxes in both sign-in policies (TestTrustedNetworkSteps). Recovery upload comes with 18.10 |
| 18.8 | Fingerprint, change detection, plans refused after outside changes (D-074) | done 16 Dec: every reviewed operation is refused when the repository's state or status changed after its review; the terminal and the page show outside changes within seconds (D-082) |
| 18.9 | Recovery in Trusted Mode: store key, start/end/before-write snapshots, changed-while-copying (D-075) | done 16 Dec: store, before-write, start and end snapshots, rechecks; `recover list --mode trusted PATH`, show and restore by id, files that kept changing named; `activity --mode trusted PATH`. Discarding a Trusted copy removes contents no copy refers to once no session of that folder runs (TestTrustedRecover) |
| 18.10 | Session lifecycle: journal, cleanup report, crash sweep of transfer repositories, `--panic`, never signalling other processes; non-dumpable supervisor checked by a test (D-076, F8) | done 16 Dec: `gitbox git --mode trusted PATH` opens with the registry question, lock, journal and snapshots, and requires `recovery.enabled`; ui, recover list and activity done; each Trusted session has its own runtime directory and record (`mode`, `repo`) holding its transfer area, so the next start (Trusted or Isolated), `--cleanup` and `--panic` find and sweep it and report Git's lock files and unfinished operations without touching them (TestTrustedCrashSweep, TestTrustedPanic); the non-dumpable supervisor is checked by TestTrustedCourierCrash |
| 18.11 | TUI and web: mode line on every screen, the three statements of addendum §6, Trusted target in headers | done 16 Dec: `gitbox --mode trusted PATH` and `gitbox ui --mode trusted PATH` (terminal and web) with TRUSTED MODE in the top bar of every screen and the three statements in the Inspector |
| 18.12 | Test suite of addendum §10 (repository, credential, recovery, lifecycle, compatibility), as an unprivileged user on bwrap and in CI on Podman | done 16 Dec, but for revocation failure (18.14): each item mapped to its tests in TRUSTED-MODE §9; added the hostile repository through both sign-in policies, the credential in no process's arguments or environment, SIGINT and SIGTERM (D-083), the next start after an interrupted session, a rebase left by the user's Git; real desktop editors UNVERIFIED |
| 18.14 | Remote revocation (D-073 b): after each network-operation session in Isolated Mode, once at the end of a Trusted session (D-078); request, confirm, report honestly | done (D-084); verified against real GitHub on 24 Dec (19.20) |
| 18.15 | Courier: one sign-in per Trusted session, a long-lived network sandbox, the broker reached only through a passed descriptor, death with the session, Docker per step (D-078) | done: courier session on bwrap with the broker reached only through descriptor 7 (tested: no socket in the runtime directory, only the forwarder holds it); Podman and Docker run each network step in a sandbox of its own instead (18.16), checked in CI on Podman; Docker UNVERIFIED |
| 18.17 | Crash: a test that kills the supervisor outright leaves no courier, sandbox process or transfer area behind; the crash report names the token kind and its expiry (D-080) | done: kill tests (courier and a detached process), sweep advice with the reported expiry, non-dumpable check; D-081 |
| 18.16 | Sign-in policy: `--sign-in-every-time`, `trusted.sign_in`, shown with the mode, both policies under the same hostile-repository tests (D-079) | done: flag and key validated, recorded in session.json, shown on the CLI's mode line, Podman and Docker fall back to every operation with a message, both policies tested through real sandboxes; the hostile tests in both policies done (18.12); every-operation and its hostile test pass in CI on Podman; Docker UNVERIFIED |
| 18.13 | Docs: THREAT_MODEL Trusted section, USER-GUIDE, README; acceptance §11 checked item by item | done 16 Dec: THREAT_MODEL §7, USER-GUIDE "Trusted Mode", README, TRUSTED-MODE §10 notes and §11 table with the tests behind each criterion |

## Phase 19 — Windows: Managed Mode (design and experiments docs/WINDOWS.md; D-086)
For students who work in Visual Studio 2022 or 2026 on shared lab PCs. S1 to S13 are the rules of WINDOWS.md §10. Linux keeps its behaviour: every task ends with `make check` and the integration tests on Linux, and with the Windows build and tests in the Windows test VM.

**A. Gitbox builds and runs on Windows**
| ID | Task | Status |
|----|------|--------|
| 19.0 | Study, threat model and experiments E1 to E10 and E12 | done |
| 19.1 | One package for the file checks that eight packages make on their own today: open without following links, "owned by me and private", lock a file, "the same file as before". Linux keeps its calls; Windows uses owner SIDs and DACLs, `LockFileEx`, reparse-point checks and file IDs. Used by activity, config, logx, uistate, workspace and runtimedir | done 24 Dec: `internal/fsafe` and `internal/winsys` (D-086 g, h), tested as a standard user and as an administrator |
| 19.2 | Build on Windows: Linux-only packages (bwrap, containers, sandboxinit, shim, egress, verify, seccomp, AppArmor, cgroup, pty) stay out by build tags, `cmd/gitbox` dispatches per platform, and every command Windows cannot run yet says so and changes nothing. A Windows job in CI builds, vets and tests | done 24 Dec: `gitbox.exe` starts; `--help`, `--version`, `explain` and `level` work, everything else refuses. The Git helper and all Git journeys of `internal/app` pass with Git for Windows, helper in process. Found and closed: discarding through a junction reached files outside the project (S13). The CI job is written but has not run on GitHub yet |
| 19.3 | Memory for secrets on Windows: `VirtualAlloc`, `VirtualLock`, excluded from error reports, zeroed at the end | done 24 Dec: `internal/auth` on both systems. A full memory dump by another program is the courier's matter (19.11) |
| 19.4 | The recovery store on Windows: capture and restore that never leave the folder or follow a link, names compared as Windows does (case, trailing dots and spaces, alternate streams, reserved names), writes that survive a crash on NTFS | done 24 Dec: `internal/recovery` on both systems. In three power cuts of the test VM all 1,401 finished snapshots were intact and in the journal. `gitbox recover upload` stays Linux-only: in Managed Mode the automatic backup does that work (19.14) |

**B. Local work without signing in**
| ID | Task | Status |
|----|------|--------|
| 19.5 | Starting processes: only listed handles, explicit standard handles (F-W16), a job per step that ends its whole tree, limits, no `GIT_*` from outside | done 24 Dec: `internal/winproc`. Windows makes each process inside its job, so nothing it starts can stay behind, and nothing of its own if Gitbox is killed just then (F-W37) |
| 19.6 | The managed repository: metadata outside the workspace, Gitbox's own Git configuration (line endings: S12), the Visual Studio ignore list from the first moment (S8), refusal of OneDrive folders, submodules and LFS, detection of a second `.git` (S11) | done 24 Dec: `internal/managed`. Git is the installed Git for Windows or else Visual Studio's own, never one from `PATH`. `Supported` names submodules, LFS, other filters, and file names Windows cannot hold or takes for the same one; the clone (19.13) and pull and switch (19.10) must call it before they write |
| 19.7 | The Git helper on a separate Git directory and working tree, and the shared Git conformance suite in this mode. No operation writes through a junction (S13) | done 24 Dec, but for what needs GitHub: 16 Git journeys of `internal/app` pass through the real `gitbox.exe`, as a standard user and as an administrator with Git for Windows, and as a standard user with only Visual Studio's own Git. The five that fetch or upload came with 19.13. They run with `GITBOX_BIN` set; the CI job has a step for it, which has not run on GitHub yet |
| 19.8 | The session: lock, journal, snapshots before each write, crash sweep, `--mode managed` in the CLI, terminal and web interfaces, console close, sign-out and shutdown events | done 24 Dec: `gitbox OWNER/REPO` (or the project's folder) opens the web page, and `git`, `recover`, `activity` and `--list` work (`internal/managed/session_windows.go`, `internal/cli/managed_windows.go`; D-086 j to m). Tested as both users: a journey by commands, the page, a killed Gitbox, and the messages that Windows sends at a shutdown and on closing. A project of Visual Studio's was saved and shown with the real `gitbox.exe`. On a signed-in desktop of the test VM: the browser opens by itself, the terminal interface works, and closing the window and locking Windows each made their copy. The first real shutdown failed to make the last copy (F-W28); it is now made without starting any other program, and a second real shutdown kept it. Sleep was tried only with Windows' message, as the VM cannot sleep |
| 19.9 | Visual Studio: find the window that has this workspace open, list unsaved files, read their text, save them on request; "no usable answer" is never taken as "nothing unsaved" | done 24 Dec: `internal/vstudio`, `internal/managed/editor_windows.go` (D-086 n). The page, the terminal interface (`v`) and `git … save` list unsaved files and have Visual Studio save them; recovery copies hold the unsaved text. Tested on the signed-in desktop with 2022 and 2026: an answer takes about 40 ms; text typed in the source and in the page designer, a new item that is only in the unsaved project file, a file never saved, two versions open at once, an open dialog, a start and a close under way. As administrator, and a file changed on the disk meanwhile, with 2022 only. A copy has the same bytes as the file that Visual Studio then saves; the two versions differ in how they write (F-W29) |
| 19.10 | Pull and switch: ask Visual Studio first (S7), check that every file to be written can be opened, never replace an ignored file, never stop halfway (S10) | done 24 Dec: `internal/gitop/writes.go`, `editorReady` in `internal/app/editor.go`, `Supported` before each (D-086 o; F-W31). Tested with files that another program holds open before and during the operation, and on the desktop with Visual Studio 2026: unsaved typing and an open dialog each stop a switch and combining, and after saving the switch works. Get latest was tested as its local half; the download came with 19.13 |

**C. The credential**
| ID | Task | Status |
|----|------|--------|
| 19.11 | The courier process of WINDOWS.md §6.1: alone in an AppContainer, tight descriptors on process, threads and token, a job of one process. The attacks of E4 and E5 become tests | done 24 Dec: `internal/courier`, `internal/winsys/spawn_windows.go`. The 25 ways in are refused to another program of the same user, as a standard user and as an administrator that does not use its debugging rights; the same attacks on an ordinary process get through. The courier cannot read the user's files, start a program or reach a server on the PC, and ends with Gitbox, also when Gitbox is ended. It reaches github.com with a checked certificate. The two-step start of the supervisor was dropped (D-086 p): Gitbox closes its own process instead |
| 19.12 | The courier's protocol: framed, versioned, size limits, only the operations named in §6.1; sign-in by device flow and revocation inside the courier. The signed-in account's name and noreply address then go on checkpoints, instead of the two environment variables (D-086 l) | done 24 Dec: `internal/courier` (messages, both sides), `internal/auth/signin.go` shared with Linux. Tested against a stand-in for GitHub: a sign-in that is refused, runs out or is cancelled, one that GitHub takes back at the end, a courier that hangs, bytes that are not the protocol. The code is shown in the terminal, the terminal interface and the web page. Against real GitHub only the part before a sign-in was tried (19.20) |
| 19.13 | Clone, fetch, get latest and upload, with Git's own `fetch-pack` and `send-pack` relayed to the courier under the push policy (D-039) | done 24 Dec: `internal/managed` (`relay_windows.go`, `github_windows.go`, `clone_windows.go`); `gitbox OWNER/REPO` downloads a project that is not on the PC. The five shared Git journeys that need GitHub now run in this mode too, through the real `gitbox.exe`. Tested: newer work on GitHub, a protected branch, replacing a branch on purpose, a transfer that is cancelled or loses the network, a download that is cut off between two files, branch names that Windows cannot hold, an empty and a private repository. The server is Git's own; github.com itself comes with 19.20 |

**D. Never losing work, never leaving a sign-in behind**
| ID | Task | Status |
|----|------|--------|
| 19.14 | Automatic backup to `gitbox/recovery/<session>/auto-<account>`, with unsaved typing (S1, S2, D-7): every few minutes and before risky steps, secrets left out, the student told who can see it before they sign in | done 24 Dec: `internal/managed/backup_windows.go`, `internal/gitop/backup.go`, the courier's own rule for backup branches, and the words for it in the terminal, the terminal interface and the page (D-086 r). An earlier backup is offered on any PC, brought back or deleted (`gitbox git R backups`). Tested against the stand-in for GitHub: unsaved typing, unuploaded checkpoints on several branches, files that are open, secret or too large, a push that GitHub refuses, no network, a session that was cut off, a second PC, a second account. Not yet against github.com (19.20) |
| 19.15 | Signing out by itself when Windows locks, sleeps, signs out or shuts down, and when the PC is idle, after a last backup (S3) | done 24 Dec: `internal/cli/signout_windows.go`, `internal/winsys` (events, time since the last input), `auth.idle_sign_out`, and "Sign out of GitHub" in the page and the terminal interface (D-086 s). Tested through the web interface against the stand-in for GitHub, with the messages that Windows sends. To try by hand in the test VM: a real lock, sleep and shutdown while signed in. Not tested: a PC with Modern Standby |
| 19.16 | Removing a finished project once GitHub has everything, Visual Studio's recovery copies included (S4), and what the next start shows after a crash (S5). How long recovery copies are kept | done 24 Dec: `internal/managed/remove_windows.go` and `standing_windows.go`, `gitbox --destroy`, the end page's "See what would be removed", and `gitbox --list`, which says of each project whose it was and whether GitHub has it (D-086 t). Tested: files that would be lost, a file that changes after the look, a file that a program has open, removals cut off at each step, projects with the same name, no network. To try by hand: with Visual Studio itself open |
| 19.17 | Databases in `App_Data`: named as not on GitHub, with a copy through LocalDB on request (S9) | done 24 Dec: `internal/managed/database_windows.go`, `gitbox git R databases`, `copy-database N` and `make-database N`, and the same in the page and the terminal interface (D-086 u). Tested with LocalDB 2025: a closed database, one in use, names with quotation marks and other scripts, a database made again from its copy, files that only look like one |

**E. Release**
| ID | Task | Status |
|----|------|--------|
| 19.18 | The journeys of E12 from start to finish with the real Gitbox, in Visual Studio 2022 and 2026 | done 24 Dec on the test VM's desktop, but for what needs GitHub (19.20): opening from the Start menu's window, unsaved typing named and saved from the page, checkpoints, a database copied while the site runs, a switch while the site runs, combining with a conflict, the end of a session; then a real lock, hibernation and shutdown with unsaved typing, of which nothing was lost. What it found was fixed: the end said nothing of unsaved typing and the next start did not offer it (D-086 w), the page claimed "Nothing is unsaved" beside a file that was, and the Start menu's window closed before its last words could be read |
| 19.19 | Installation into Program Files by an administrator (S6), update and removal; user guide, threat model, README | done 24 Dec: `install.ps1`, a `windows-amd64` archive in every release, `config.json` beside the program for the whole PC, `gitbox` alone asks for a project (D-086 v). [WINDOWS-GUIDE.md](WINDOWS-GUIDE.md), [INSTALL.md](INSTALL.md#windows), THREAT_MODEL §8. Tested in the VM with an administrator and a standard account: installation, update, removal, the PATH as it was before, wrong and missing signatures, damaged archives, a release that does not start, Gitbox running meanwhile; and the Git journeys with the installed program under the standard account. Not tested: a real release and its key, which do not exist yet |
| 19.20 | Against real GitHub, with an account and repository of Nishant's choice | done 24 Dec with a throwaway account, its public repository with a protected `main`, and a GitHub App: three sign-ins by device flow, each taken back at the end with GitHub's confirmation; download; checkpoints under the account's noreply address; the backup branch within a minute, with files in no checkpoint, and gone once all was uploaded; an upload refused because a teammate had uploaded, combining on the page, the upload of the result; a pull request merged on GitHub and Get latest over half-finished files; the project taken off the PC with work only in the backup, and brought back under another Windows account with the same bytes; a new branch from the terminal interface. What it found was fixed: no way to combine on the page (19.21), a checkpoint in the backup taken for uploaded, a page that said nothing of the sign-out (D-086 y), and "up to date" for a branch that GitHub does not have. The same day with the account's private repository, on Windows and in the Linux VM: on Windows download, backup, combining with work uploaded from Linux, removal with work only in the backup and bringing it back with the same bytes; Isolated Mode with clone, push, pull and a new branch, no credential in the sandbox, a deleted branch and a moved tag refused; Trusted Mode with get, upload and get under one sign-in; `recover upload`, signed in through an OAuth App. Found and fixed: the end of one session signs the account out in all others, which went on without noticing (D-084 f); one network dropout ended a sign-in under way (D-040); in Trusted Mode the sign-in wrote over the terminal interface. Not tested there: unsaved typing in a real backup, more than one account in a repository, a sign-in that runs out after 8 hours |
| 19.21 | Combining with GitHub's copy of the branch on the page, "Keep both" (found by 19.20) | done 24 Dec: `internal/web/combine.go`, `TakeBoth` in `internal/gitop/inside.go` (D-086 x) |
| 19.22 | From a folder on the PC to "Your project is on GitHub" (FIRST-RUN.md steps 6 to 10) | built 27 Dec: `internal/web/place.go`, `internal/cli/place_windows.go`, `internal/managed/{source,bring}_windows.go`, `internal/winsys/folder_windows.go`, `internal/qr` (D-089). Tested on Windows as a standard user and as an administrator: cuts at each step, by Stop, a lock and a killed Gitbox, with the old folder the same by hash, time and name each time. By hand on the test VM's desktop with Visual Studio 2022, against a stand-in for GitHub: a Web Forms project with a database in use and unsaved typing. To do with Nishant: github.com itself, and a phone that reads the pictures |

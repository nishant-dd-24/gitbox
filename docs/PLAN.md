# Gitbox build plan

Phases follow SRS §14 and §17, then the post-v0.1 order Nishant set on 2026-12-15:
Docker/Podman → hardening → fallbacks → failure handling → emergency protocols → ease of use.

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
| 1.6 | Host probes: kernel, arch, namespaces (via bwrap probe), AppArmor userns restriction, bwrap version/setuid, cgroup v2 delegation, runtime dir | todo |
| 1.7 | `gitbox --check` report with per-profile verdict and exit codes | todo |
| 1.R | Phase 1 review | todo |

## Phase 2 — Bubblewrap MVP
| ID | Task | Status |
|----|------|--------|
| 2.1 | Backend interface, registry, selection (explicit never substitutes) — pulled into Phase 1 for `--check` | done |
| 2.2 | Workspace manager: id validation, path safety, ownership, metadata, conflict detection | todo |
| 2.3 | Runtime dir (memory-backed, 0700, fs-type check) and generated `/etc` | todo |
| 2.4 | bwrap argument builder (layout §5 of DESIGN) | todo |
| 2.5 | `__init`: control pipes, in-sandbox verifier, shell launch | todo |
| 2.6 | Host-side verifier (namespace inode comparison) | todo |
| 2.7 | Run shell / command end to end; integration tests as unprivileged user | todo |
| 2.8 | Adversarial conformance suite v1 (fs, sock, env, proc, priv) | todo |
| 2.R | Phase 2 review | todo |

## Phase 3 — Lifecycle supervision
| ID | Task | Status |
|----|------|--------|
| 3.1 | Session state machine with validated transitions | todo |
| 3.2 | pty allocation, raw mode, resize, relay | todo |
| 3.3 | Signal handling (HUP/INT/TERM), terminal-closure detection | todo |
| 3.4 | Cleanup orchestration with verified steps and explicit failure report | todo |
| 3.5 | Stale-session sweep and `--cleanup` | todo |
| 3.6 | Conformance: detached processes, terminal closure, supervisor SIGKILL | todo |
| 3.R | Phase 3 review | todo |

## Phase 4 — Network and resource controls
| ID | Task | Status |
|----|------|--------|
| 4.1 | Egress proxy with allowlist and address vetting | todo |
| 4.2 | In-sandbox shims and proxy env; network verification | todo |
| 4.3 | cgroup v2: discovery, systemd-run delegation, limits, CLONE_INTO_CGROUP, cgroup.kill | todo |
| 4.4 | tmpfs sizes, RLIMIT_NOFILE, execution timeout | todo |
| 4.5 | Conformance: net-*, res-* | todo |
| 4.R | Phase 4 review; gate for Phase 5 | todo |

## Phase 5 — Authentication
| ID | Task | Status |
|----|------|--------|
| 5.1 | Device-flow client (cancel, slow_down, expiry, denial) | todo |
| 5.2 | In-memory token store, wipe, non-dumpable supervisor | todo |
| 5.3 | Git smart-HTTP broker with strict request filter | todo |
| 5.4 | Clone/reopen through broker, remote rewrite | todo |
| 5.5 | Conformance: cred-*, git-hooks; fake-GitHub integration test | todo |
| 5.R | Phase 5 review | todo |

v0.1.0 = Phases 0–5 (SRS §13, §17).

## Phase 6 — Docker and Podman
| ID | Task | Status |
|----|------|--------|
| 6.1 | Shared container backend: rootless detection, refuse rootful | todo |
| 6.2 | `docker run`/`podman run` argument builder (ro root, cap-drop ALL, no-new-privileges, limits, `--network none`, tmpfs, explicit mounts, `--rm`) | todo |
| 6.3 | Pinned image requirement (digest), runtime image Containerfile | todo |
| 6.4 | Same conformance suite against container backends | todo |
| 6.R | Phase 6 review | todo |

## Phase 7 — Hardening
| ID | Task | Status |
|----|------|--------|
| 7.1 | seccomp denylist (classic BPF, x86_64) passed via `--seccomp` | todo |
| 7.2 | Optional `mlock` of token buffer; RLIMIT_CORE=0 | todo |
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

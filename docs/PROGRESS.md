# Progress log

Build host: Ubuntu 24.04.5, kernel 6.18 x86_64, Go 1.27.5, bubblewrap 0.9.0 (not setuid). Tests run as unprivileged user `gbtest` where isolation is exercised.

Build-host limits (anything depending on them is marked UNVERIFIED):
- cgroup v2 is mounted in hybrid mode with only `hugetlb`; `memory`, `pids`, `cpu` are on cgroup v1. Real v2 limit enforcement cannot be exercised here.
- No systemd user session (`systemd-run --user` fails: no bus).
- No Docker daemon, no Podman.
- No registered GitHub App, so a real device flow cannot run.

## Phase 0 — done (2026-12-15)
- SRS saved verbatim; threat model, TDD, plan, decisions written.
- bwrap probe as `gbtest`: `--unshare-user --unshare-all --disable-userns --cap-drop ALL --new-session --size` all work; inside: CapEff/CapBnd 0, NoNewPrivs 1, only `lo`, `--size 1MiB` tmpfs stops writes at 1 MiB, nested `unshare -U` refused, `--info-fd` reports child pid and namespace inodes.
- Review: design covers every SRS §13 criterion; criteria 7 (limits) and 9 (real device flow) cannot be fully exercised on this host and will be marked UNVERIFIED.

## Phase 1 — done (2026-12-15)
Built: Go module (stdlib only), version stamping, `make check` gate; redacting logger; CLI parser; JSON config with validation; `strict`/`standard` profiles; runtime-dir selection; cgroup v2 discovery; host facts; backend interface and fail-closed selection (task 2.1 pulled forward); bwrap detection and probe sandbox; in-sandbox state collector and checks; `gitbox --check`.

Verified on build host as unprivileged `gbtest`: `gitbox --check` launches the probe sandbox and confirms, from inside, separate user/mnt/pid/net/ipc/uts namespaces, NoNewPrivs=1, empty capability sets, nested userns blocked (ENOSPC), 1 MiB tmpfs limit; runtime dir `/dev/shm/gitbox-<uid>` (no XDG_RUNTIME_DIR under `su`). Verdict correctly reports strict and standard as NOT SATISFIED because egress, pty, rlimit and cgroup enforcement are not implemented yet; exit code 1.

Review findings:
- `--verbose` and `--log-file` are parsed but not wired yet → wire in Phase 3 with the session logger.
- `--check` runs the probe once per backend (cached); Select reuses the cache.
- Probe needs `gitbox` to be a static binary readable by the user; `make build` uses CGO_ENABLED=0. Documented requirement for packaging (Phase 11).
- Unit tests: cli, config, profile, backend selection, cgroup discovery (fake trees), runtimedir (real /dev/shm), verify (every violation has a negative case), logx.

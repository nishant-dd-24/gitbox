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

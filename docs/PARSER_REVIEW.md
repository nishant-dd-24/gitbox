# Host-side input review (PLAN 7.4)

Reviewed 15 Dec 2026 at the commit that adds this file. The question for
each entry: what on the host reads bytes that something less trusted
than the supervisor chose, how much of it is read, and what happens to
it. "Sandbox" means code running in the session, which is assumed
hostile. Findings are numbered; each was fixed in its own commit with a
test that fails without the fix.

## Read from the sandbox

| Input | Where | Bounds | Tests |
|---|---|---|---|
| CONNECT request on the egress socket | `egress.readConnect` | 8 KiB and 10 s for the request; host must pass `config.ParseAllow`; IP literals refused; 64 tunnels, and 64 more connections still sending their request; 100 new connections then 20/s; idle tunnels closed after 10 min | `FuzzReadConnect` (45 s, 1.6M inputs), refusal table |
| Bytes inside an egress tunnel | `egress.splice` | not parsed, copied as is (TLS between the sandbox and the server) | tunnel tests |
| HTTP request on the git socket | `broker.parse` and `net/http` | 16 KiB headers in 10 s; exact path, method, query and content type; 16 at once; 60 then 5/s | `FuzzParseRoute` (60 s, 2.3M inputs), broker tests |
| Push request body (pkt-lines) | `broker.ReadCommands` | 65520-byte packets, 1000 commands, push certificates refused, compressed pushes refused; 2 GiB body | `FuzzReadCommands` (7.5) |
| Sandbox report on the control pipe | `bwrap.Verify`, `container.Verify` | 1 MiB within the report timeout; written by Gitbox's own `__init` before any user code runs, and then checked against the host's own view (namespaces, mounts, filter hash) rather than trusted | verification and conformance suites |
| Terminal output | `session` terminal copy | passed to the user's terminal unchanged, by design (a terminal is what the user asked for); escape-sequence risk is listed in THREAT_MODEL | PTY tests |
| Workspace contents | `workspace.Open` (only `Lstat` of `.git`), `workspace.Destroy` | the host never reads files from the workspace; it only checks the directory itself and deletes it | workspace tests |

**Finding 1 (fixed):** `readConnect` used `strconv.Atoi` for the port,
which also takes `+443` and `0443`. They mapped to the right port, so no
allowlist bypass, but the parser now accepts plain decimal only.

**Finding 2 (fixed):** `gitbox --destroy` used `os.RemoveAll`. Code in
the sandbox can leave directories without permissions, and the removal
then stopped half way with "permission denied". The removal now makes
the tree's directories accessible through `O_NOFOLLOW` descriptors and
tries again; symbolic links are never followed, and a test checks that a
directory a link points to is left unchanged.

## Read from GitHub

| Input | Where | Bounds | Notes |
|---|---|---|---|
| Device flow and token responses | `auth.Flow` | 64 KiB; JSON into fixed structs; unknown fields ignored | error text shown through `textsafe` (7.8) |
| Repository lookup, installations | `auth.LookupRepository`, `auth.Reach` | 256 KiB a page; at most 10 pages; `full_name` must match | redirects refused |
| Receive-pack advertisement | `broker.ParseAdvert` | 64 MiB | `FuzzParseAdvert` (7.5) |
| Fetch and push responses | broker | streamed to the sandbox, not parsed; only content-type and caching headers pass | |

## Read from the host itself

Configuration (`config.Load`: the user's own file, strict JSON, unknown
keys refused), `session.json` and `workspaces.json` (written by Gitbox in
directories it checks are private and that are never mounted into a
sandbox), `/proc` and cgroup files (the kernel), `podman`/`docker`
`info` and `inspect` output (the engine, which Gitbox already trusts to
run the sandbox), and `git --version` from `__gitprep` (only used for a
warning, shown through `textsafe`). None of these is reachable by the
sandbox.

## Not covered

The kernel's own parsing of what the sandbox sends through system calls
is outside this review (THREAT_MODEL, residual risks). The Bubbletea TUI
and the local web UI (Phases 13 to 17) do not exist yet; each gets its
own entry here when it is built.

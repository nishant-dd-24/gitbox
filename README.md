# Gitbox

Disposable, isolated development environment for working on GitHub repositories from untrusted Linux machines. No SSH keys or long-lived tokens on the host; repository code runs in a rootless Bubblewrap sandbox; everything except the workspace is destroyed when the terminal closes.

Status: under construction (v0.1 in progress). See `docs/PLAN.md` and `docs/PROGRESS.md`.

- Requirements: `docs/SRS-v0.1.0.md`
- Threat model: `docs/THREAT_MODEL.md`
- Design: `docs/DESIGN.md`
- Decisions: `docs/DECISIONS.md`

Licence: MIT.

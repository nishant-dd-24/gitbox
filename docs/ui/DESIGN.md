# DESIGN.md — Gitbox UI Specification

## 1. Design Brief
- **Purpose:** Host-side controller for disposable, sandboxed Linux dev sessions and safe Git workflows (embedded in Go binary via `//go:embed`, served on `127.0.0.1` with per-session auth token; paired with Bubbletea TUI fallback).
- **Primary users:** Beginners (guided checkpoints/recovery), Advanced devs (diffs/branches/rebasing), Experts (sandbox/cgroup/broker telemetry).
- **Primary tasks:** Verify host & authenticate via phone (`Preflight / Device Auth`), review/checkpoint/sync (`Workbench`), inspect history & restore snapshots (`Activity`), audit live isolation (`Inspector`), verify deterministic wipe (`Teardown`).
- **Aesthetic direction:** Archival Workbench — high-density utilitarian instrument, warm archival paper canvas, ink-charcoal typography, 1px hairline grid, zero card bloat, zero decorative status pills.
- **Persistence cue:** Ephemeral session/sandbox state lives in the recessed top ledger bar; persistent workspace and recovery data live on base/elevated paper below the hairline.
- **Surfaces:** Base `#F5F4EF`, recessed `#ECEAE3`, elevated `#FAF9F6`, hairline `#D6D3C9` (no pure `#000`/`#fff`).
- **Ink & Accent:** Primary ink `#18191B`, muted `#55585C`; single interactive accent Prussian blue `#1B4D7E`; semantic only: ok `#1F6E43`, warn `#9A5B13`, danger `#B42318`.
- **Typography:** Self-hosted `IBM Plex Sans` (400/500/600; 13/14/18/24px scale; 45–75ch prose) + `IBM Plex Mono` (`tabular-nums`; strictly for paths, diffs, commit hashes, telemetry, and device auth codes).
- **Geometry:** Tight radii (`2px` controls, `4px` containers/dialogs); 4px spacing scale (`4, 8, 12, 16, 24, 32`); dividers and surface tone shifts instead of drop shadows.
- **Motion:** One view-level entrance/transition max (`180ms ease-out`, `opacity`/`transform` only); full `prefers-reduced-motion` support; no pulsing dots or bounce easing.
- **Copy:** Verb + object labels (`Save checkpoint`, `Upload 2 checkpoints`, `End session and wipe`); plain-language errors with cause + fix; experience level changes copy & exposed drawers, never security guarantees.
- **Verification:** Embedded assets only (zero external CDN/font requests); responsive `360px`–`1440px`; tested with 0/1/100+ files, long paths, 500-char messages, and WCAG AA contrast (`4.5:1` body / `3:1` large).

---

## 2. Design Tokens (`tokens.css`)
**Rule:** Define all tokens in `tokens.css` first. Components must **only** consume CSS custom properties—no raw hex values, pixel sizes, or font-family strings inside component styles.

```css
:root {
  /* Surfaces (tinted toward warm archival paper; no pure #000/#fff) */
  --bg-base: #F5F4EF;
  --bg-recessed: #ECEAE3;
  --bg-elevated: #FAF9F6;
  --bg-hover: #E9E7DF;
  --bg-warn-subtle: #FAF3E6;
  --bg-danger-subtle: #FBECEB;
  --bg-ok-subtle: #EAF4EE;

  /* Borders */
  --border-hairline: #D6D3C9;
  --border-strong: #B8B4A7;

  /* Ink */
  --ink-primary: #18191B;
  --ink-secondary: #55585C;
  --ink-inverse: #FAF9F6;

  /* Brand Accent (sole interactive hue) */
  --accent-primary: #1B4D7E;
  --accent-hover: #143B61;
  --accent-subtle: #E8EFF6;

  /* Semantic (state only) */
  --state-ok: #1F6E43;
  --state-warn: #9A5B13;
  --state-danger: #B42318;

  /* Diff */
  --diff-add-bg: #E9F5EE;
  --diff-add-ink: #165232;
  --diff-del-bg: #FCECEB;
  --diff-del-ink: #8E1B13;

  /* Typography */
  --font-sans: "IBM Plex Sans", sans-serif;
  --font-mono: "IBM Plex Mono", monospace;

  --text-xs: 0.75rem;    /* 12px - tabular metadata */
  --text-sm: 0.8125rem;  /* 13px - dense UI controls */
  --text-base: 0.875rem; /* 14px - body & prose */
  --text-lg: 1.125rem;   /* 18px - section headings */
  --text-xl: 1.5rem;     /* 24px - page titles & device auth code */

  --weight-regular: 400;
  --weight-medium: 500;
  --weight-semibold: 600;

  --measure-prose: 65ch;

  /* Spacing (4px base scale) */
  --space-1: 0.25rem;  /* 4px */
  --space-2: 0.5rem;   /* 8px */
  --space-3: 0.75rem;  /* 12px */
  --space-4: 1rem;     /* 16px */
  --space-6: 1.5rem;   /* 24px */
  --space-8: 2rem;     /* 32px */

  /* Geometry */
  --radius-control: 2px;
  --radius-container: 4px;
  --border-width: 1px;

  /* Layout */
  --topbar-height: 3rem;       /* 48px */
  --rail-width: 18.75rem;      /* 300px */
  --gate-max-width: 40rem;     /* 640px */

  /* Motion */
  --duration-view: 180ms;
  --ease-out: cubic-bezier(0.16, 1, 0.3, 1);

  /* Focus */
  --focus-ring: 0 0 0 2px var(--bg-elevated), 0 0 0 4px var(--accent-primary);
}

@media (prefers-reduced-motion: reduce) {
  :root {
    --duration-view: 0ms;
  }
}
```

---

## 3. Screen Inventory & Layout Contract

### A. Preflight & Host Capability Gate (`max-width: var(--gate-max-width)`, flush-left)
- Header: `gitbox <version> · PREFLIGHT` + Backend selector (`Bubblewrap`, `Rootless Podman`, `Rootless Docker`).
- Capability checklist: `PASS` / `FAIL` in monospace (`tabular-nums`) for User/PID/Mount namespaces, Network isolation, cgroups v2, and Workspace path.
- **Fail-closed rule:** Any `FAIL` disables `Continue to sign in`, renders an inline vermilion (`--state-danger`) cause + fix block, and never silently downgrades isolation.
- Experience level selector (`Beginner` / `Advanced` / `Expert`) persisted as presentation preference only.

### B. GitHub Device Auth Gate (`max-width: var(--gate-max-width)`, flush-left)
- Explicit instruction: *"Sign in on your phone, not on this computer."*
- 144×144px QR code + `github.com/login/device` + one-time code in `--text-xl` `--font-mono` (`--weight-semibold`, `0.12em` letter-spacing) with `Copy code` button.
- Calm tabular countdown (`Expires in 14:42`)—no spinners or pulsing dots. Expired state dims code and offers `Request new code`.

### C. Workspace Workbench (Default View)
- **Top Ledger Bar (`--bg-recessed`, `1px` bottom `--border-hairline`):** Repo name, 3-tab nav (`Workbench`, `Activity`, `Inspector`), compact isolation summary, experience-level switcher, external editor button (`Open Neovim`), and `End` session button.
- **Conditional Recovery Strip (`--bg-warn-subtle`):** Appears only when un-uploaded local snapshots exist. Calm copy (*"Nothing has been lost"*), with `Review changes`, `Restore work`, `Discard snapshot`.
- **Split-Pane Grid (`--rail-width` left rail on `--bg-base`, fluid right pane on `--bg-elevated`):**
  - **Left Rail:** Branch/sync header + changed/untracked file list (filename primary, middle-truncated parent path secondary, single-char monospace status `M/A/D/?`) + pinned Checkpoint Composer.
  - **Main Pane:** Unified/Split inline diff with monospace line numbers (`tabular-nums`), or clean-state summary when 0 files are modified.
- **Single Primary Action Rule:**
  1. Uncommitted files selected → `Save checkpoint` (`--accent-primary`).
  2. Clean working tree, local commits ahead → `Upload N checkpoints` (`--accent-primary`).
  3. Clean & synced → `Open <Editor>` (`--accent-primary`).
- **360px Mobile:** Split-pane collapses into a 2-tab bar (`Files (N)` | `Diff`); Checkpoint Composer docks at the bottom of `Files`.

### D. Activity & Branches View
- **Left Rail (`280px`, `--bg-base`):** Work areas / branches with ahead/behind counts (`↑2 ↓0`), `+ New work area`, and Recovery Snapshots list.
- **Main Pane (`--bg-elevated`):** Chronological activity ledger filterable by `All / Local / Remote / Recovery`.
- **Reversibility honesty:** Every row labels `LOCAL · REVERSIBLE` or `REMOTE · PUBLISHED`. Published items offer `Revert via new commit`, never casual `Undo`.
- **Destructive ops (Reset / Delete branch / Force push):** Require inline impact preview and pre-checked local recovery snapshot.

### E. Security & Environment Inspector
- Header: `ISOLATION CONTRACT · VERIFIED AT <timestamp>` + `Re-run security check`.
- Two-column hairline grid (`1fr 1fr`, stacking at `<768px`):
  1. **Filesystem Mounts (Verified):** Exact mount points, `ro`/`rw`, persistent vs. `tmpfs`, and blocked host paths (`$HOME`, `~/.ssh`).
  2. **Resource Limits (cgroup v2):** 1px hairline meters (`--border-hairline` track, `--ink-primary` fill, `--state-warn` ≥80%, `--state-danger` ≥95%) with `tabular-nums` values.
  3. **Authentication Broker:** Host-side boundary, memory-only storage, leak check count.
  4. **Network Policy:** Deny-all + egress proxy allowlist.
- Full-width **Ephemeral Session Log** at bottom (zero tokens/credentials logged) + `Copy report`.

### F. Session Teardown & Wipe
- **Beat 1 (if unsaved work):** Lists modified files and un-uploaded checkpoints; offers pre-checked local recovery snapshot and optional recovery branch upload; explicit `End session and wipe` button.
- **Beat 2 (Deterministic Destruction Ledger):** Sequential `PENDING` → `DONE` / `SKIPPED` / `FAILED` checklist (processes terminated, broker stopped & zeroed, OAuth token revoked, tmpfs unmounted, sockets removed). Offline revocation reports `SKIPPED` in `--state-warn`, never a fake green checkmark.

---

## 4. Progressive Disclosure Matrix
Experience level changes copy and exposed drawers **only**—never security isolation.

| Area | Beginner | Advanced | Expert |
| :--- | :--- | :--- | :--- |
| **Top Ledger** | `Isolated · bwrap` | `bwrap · 0.41/2.0 GiB · net: allowlist` | `bwrap · pid/mnt/net/user · 412M/2G · 18/256 pids · broker: ok` |
| **Git Labels** | `Save checkpoint`, `Upload`, `Get latest`, `Work area` (optional Git note) | `Commit`, `Push`, `Pull`, `Branch` | Same + exact command preview |
| **Staging** | File-level checkboxes | File + hunk staging | File + hunk + discard/amend/rebase/cherry-pick |
| **Inspector** | 4-line plain summary + `Inspect technical details` toggle | Full tables + session allowlist/limit controls | Full tables + raw mountinfo + adversarial self-test |

---

## 5. Strict Bans (Audit Before Done)
- **No** Inter/Roboto/Open Sans/system-ui defaults; **no** decorative uppercase micro-labels above headings.
- **No** purple/indigo gradients, Tailwind indigo/violet accents, cyan/neon on dark, pure `#000`/`#fff`, or >1 brand accent hue.
- **No** cards inside cards, uniform shadows, glassmorphism, emoji as icons, pulsing status dots, rounded status pills (`New`/`Live`/`Active`/`Modified`), or decorative sparklines.
- **No** `"Submit"`, `"OK"`, `"Click here"`, `"Something went wrong"`, or lorem ipsum / `"John Doe"`.

---

## 6. Agent Verification Checklist (Mandatory)
1. Render and screenshot all views at `360px`, `768px`, and `1440px` (Playwright or equivalent); inspect screenshots.
2. Audit rendered output line-by-line against Section 5 (Strict Bans) and fix every violation.
3. Grep component files for raw hex colors, `px` values, or `font-family` declarations outside `tokens.css`; move any matches into tokens.
4. Test realistic extremes: 0 files, 1 file, 100+ files, 120-char nested file paths, 500-char commit messages, offline revocation, and merge conflict state.
5. Verify keyboard navigation, `:focus-visible` rings, semantic landmarks, and WCAG AA contrast (`4.5:1` / `3:1`).

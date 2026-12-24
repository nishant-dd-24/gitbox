# DESIGN.md — Gitbox UI Specification

## 1. Design Brief

Accepted by Nishant on 24 December 2026 (D-087). It replaces the "Archival Workbench" brief. The reasons, the parts and the pictures are in [`docs/product-ux/DESIGN_SYSTEM.md`](../product-ux/DESIGN_SYSTEM.md).

- **Purpose:** the place beside Visual Studio that answers "where is my work, and what do I do next?"
- **Audience:** first, students new to Git on shared Windows PCs. Then developers on Linux, who choose more detail.
- **Main task of each view:** Home, open a project. Work, do the next step. History, find or bring back something. Details, look underneath.
- **Direction:** quiet confidence. Paper and ink by day, ink and paper by night, one Prussian blue for what can be pressed. A large plain sentence at the top, quiet rows below.
- **Type:** IBM Plex Sans for all language: 28, 18, 16, 15, 13. IBM Plex Mono for code (14) and the GitHub code (32) only.
- **Colour:** light `#FAF9F7` and `#18191B`, dark `#161719` and `#EAE9E6`. Green, brown and red only for state, always with words.
- **Shape:** 6 for controls, 10 for what holds them. Space before lines, lines before boxes. A shadow only for the message box, menus and dialogs.
- **Spacing:** 4, 8, 12, 16, 24, 32, 48, 80.
- **Motion:** 120 ms for an answer, 180 ms for a new view, none with reduced motion. Only tone, opacity and transform.
- **Icons:** six signs, one line width, never without a word.
- **Voice:** says what is, then what to do. Uses names, days and file names. Never blames.
- **Rejected:** two equal panes, because the main button left the screen. Cards, a side bar, a component library, because one page with three places needs none.
- **Verification:** no request to another address; 360 to 1440 pixels wide; 0, 1 and 100 files, long paths, messages of 500 characters; text at least 4.5 to 1 and edges of fields at least 3 to 1, in both themes.

The views of section 3 stay as they are until the tasks of [`docs/product-ux/IMPLEMENTATION_ROADMAP.md`](../product-ux/IMPLEMENTATION_ROADMAP.md) rebuild them. Until W-12 the page is fixed to the light theme.

---

## 2. Design Tokens (`tokens.css`)
**Rule:** Define all tokens in `tokens.css` first. Components must **only** consume CSS custom properties—no raw hex values, pixel sizes, or font-family strings inside component styles. A colour is one line with both themes, light first. The terminal interface takes the light values.

```css
:root {
  /* Follows Windows. A choice in Details sets data-theme on <html> */
  color-scheme: light dark;

  /* Surfaces: paper by day, ink by night (first value light, second dark) */
  --bg-base: light-dark(#FAF9F7, #161719);
  --bg-recessed: light-dark(#F2F1EE, #0F1013);
  --bg-elevated: light-dark(#FEFEFD, #1E2023);
  --bg-hover: light-dark(#EBEAE7, #26282B);
  --bg-warn-subtle: light-dark(#FAF2E6, #2F2416);
  --bg-danger-subtle: light-dark(#FBEEEC, #381E1C);
  --bg-ok-subtle: light-dark(#ECF6EF, #19281E);

  /* Borders */
  --border-hairline: light-dark(#E4E3E0, #2C2E31);  /* between parts */
  --border-soft: light-dark(#CAC9C5, #45484C);      /* buttons */
  --border-strong: light-dark(#8C8B84, #71747B);    /* text boxes, 3:1 */

  /* Ink */
  --ink-primary: light-dark(#18191B, #EAE9E6);
  --ink-secondary: light-dark(#54575B, #A7A9AE);
  --ink-inverse: #FAFAF9;                           /* on a filled button */

  /* Brand accent (sole interactive hue) */
  --accent-primary: light-dark(#1B4D7E, #8FBAE8);   /* words, focus */
  --accent-hover: light-dark(#143B61, #AECEF1);
  --accent-subtle: light-dark(#E9F1F9, #192A3C);
  --button-bg: light-dark(#1B4D7E, #346CA3);        /* the main button */
  --button-hover: light-dark(#143B61, #3C74AB);

  /* Semantic (state only) */
  --state-ok: light-dark(#1F6E43, #7EC798);
  --state-warn: light-dark(#8C5210, #E4B572);
  --state-danger: light-dark(#B42318, #F08F87);
  --button-danger: light-dark(#B42318, #B4433A);

  /* Diff (from the advanced level up) */
  --diff-add-bg: light-dark(#E9F5EE, #19281E);
  --diff-add-ink: light-dark(#165232, #A6DDB8);
  --diff-del-bg: light-dark(#FCECEB, #381E1C);
  --diff-del-ink: light-dark(#8E1B13, #F6B4AE);

  /* Typography (100% = the size the student chose, normally 16px) */
  --font-sans: "IBM Plex Sans", sans-serif;
  --font-mono: "IBM Plex Mono", monospace;

  --text-sm: 0.8125rem;  /* 13px - times, file names, hints */
  --text-code: 0.875rem; /* 14px - lines of code */
  --text-ui: 0.9375rem;  /* 15px - buttons, rows, menus */
  --text-base: 1rem;     /* 16px - sentences, text boxes */
  --text-lg: 1.125rem;   /* 18px - sections */
  --text-xl: 1.75rem;    /* 28px - the headline of a view */
  --text-display: 2rem;  /* 32px - the GitHub code, nothing else */

  --weight-regular: 400;
  --weight-medium: 500;
  --weight-semibold: 600;

  --leading-tight: 1.2;  /* headlines */
  --leading-body: 1.5;
  --tracking-tight: -0.014em;
  --measure-prose: 65ch;

  /* Spacing (4px base scale) */
  --space-1: 0.25rem;  /* 4px */
  --space-2: 0.5rem;   /* 8px */
  --space-3: 0.75rem;  /* 12px */
  --space-4: 1rem;     /* 16px */
  --space-6: 1.5rem;   /* 24px */
  --space-8: 2rem;     /* 32px */
  --space-12: 3rem;    /* 48px */
  --space-20: 5rem;    /* 80px */

  /* Geometry */
  --radius-control: 6px;
  --radius-container: 10px;
  --border-width: 1px;
  --control-height: 2.25rem;       /* 36px */
  --control-height-main: 2.5rem;   /* 40px, also a row */
  --control-height-small: 1.75rem; /* 28px, beside a fact */
  --icon-size: 1.125rem;           /* 18px */

  /* Layout */
  --topbar-height: 3.5rem;    /* 56px */
  --page-width: 66rem;        /* 1056px */
  --side-width: 18.5rem;      /* 296px */
  --reading-width: 44rem;     /* 704px */

  /* Elevation: raised for the message box, float for menus and dialogs */
  --shadow-raised: 0 1px 2px light-dark(rgb(24 25 27 / 0.05), rgb(0 0 0 / 0.35)),
    0 2px 8px light-dark(rgb(24 25 27 / 0.04), rgb(0 0 0 / 0));
  --shadow-float: 0 8px 28px light-dark(rgb(24 25 27 / 0.14), rgb(0 0 0 / 0.5));

  /* Motion */
  --duration-quick: 120ms;
  --duration-view: 180ms;
  --ease-out: cubic-bezier(0.16, 1, 0.3, 1);

  /* Focus: a line, not a shadow, so that high contrast keeps it */
  --focus-width: 2px;
  --focus-offset: 2px;

  /* Until the last view that uses them is rebuilt, then they go */
  --text-xs: 0.8125rem;        /* 13px, as --text-sm: nothing is smaller */
  --rail-width: 18.75rem;      /* 300px */
  --gate-max-width: 44rem;     /* as --reading-width */
  --focus-ring: 0 0 0 2px var(--bg-elevated), 0 0 0 4px var(--accent-primary);
}

:root[data-theme="light"] {
  color-scheme: light;
}

:root[data-theme="dark"] {
  color-scheme: dark;
}

@media (prefers-reduced-motion: reduce) {
  :root {
    --duration-quick: 0ms;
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

In Managed Mode (Windows, students) the level is Beginner until somebody chooses another one in the page. There is no isolation to show there, and a beginner sees no word of Git's own.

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

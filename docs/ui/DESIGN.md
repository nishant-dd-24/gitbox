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

### A2. Home (Managed Mode, before a project is open)
- **Bar:** `Gitbox`, `Help`, the GitHub account, and `Sign out` or `Close Gitbox`. No places.
- **With projects on this PC:** the headline "Projects on this PC", one row for each, hairline between them: the name, whose work it was and whether GitHub has it, and `Open`, `Show it` (in another window) or `Get it again` (its folder is gone). One button is the main one only if the project is open already, or was last used by whoever is signed in.
- **Signed in:** below, the account's other projects with `Get`, 40 at first, and from ten on a field to find one.
- **The first time:** three numbered steps, sign in, choose, open in Visual Studio. Without a GitHub app the address comes first.
- **A download:** what it is, the amount so far in `--text-lg`, and `Stop`. No bar, as GitHub does not say how much is to come.
- **Signed in, with nothing on this PC yet:** "Where is your project?" `On this PC` is the main button. Below it the projects on GitHub, and last `Start a new one`. An empty project has `Put my project in it` beside `Get`. Where the list of projects is the page, the same way stands below it as "Not on GitHub yet?".
- **The window:** the title is the state and the project's name. The mark is a check in a dark blue square with round corners, `assets/icon.svg`.

### A3. A folder on its way to GitHub (Managed Mode)
- One headline, one main button and a quiet `Cancel` for each stage. The path stands under the headline and may break anywhere.
- **Look:** "StudentWeb is ready to go to GitHub", `Put it on GitHub`, then what Gitbox does, then what stays off GitHub by kind, four names of each at first. Before that, where it applies: no project in the folder, the solution one folder up, files not saved or open in another program.
- **Make:** three numbered steps and the QR picture, as in B. The name and "Private" are in words too, because an app on the phone may not fill them in. The main button, `I pressed Create repository`, stands below the steps.
- **Allow:** the same form, for the projects that Gitbox may use. **Wait:** in words, without a spinner; `Look again`. **Which:** only if it is not clear which new project is the right one, one button with the name for each. A single new project that Gitbox did not propose is shown the same way, under "Is this your new project?".
- Both pictures have the way without a phone below them, for a PC of one's own.
- **Arrived:** "Your project is on GitHub", the new folder, `Open in Visual Studio`, then the old folder and what is only on this PC. If the upload failed, the headline says so and `Go to the project` is the main button. It is shown once, and any other place ends it.

### B. Signing In to GitHub (its own view while a code waits)
- Three numbered steps: scan the picture, type the code, press Authorize. The QR picture is `https://github.com/login/device`, always the same and part of the page; it stays dark on light in every theme.
- The code in `--text-display` `--font-mono`, "Copy the code", "Get a new code", and in words how long it works. No spinner. A code that ran out goes, and the way to a new one stays.
- Below: who can see the backup, that the password stays on the phone, and "Not now". Last, for a PC of one's own, the way without a phone.
- If a sign-in is needed once more, one sentence above the steps says why.

### C. Work (Default View)
- **Bar (`--topbar-height`, hairline below, aligned to `--page-width`):** project name, the three places (`Work`, `History`, `Details`), `Help`, the GitHub account, `End session`. One row from 768px, two below. The Linux modes add the isolation line and the experience level. "Skip to the next step" is the first stop of the keyboard.
- **Task (left):** the result of the last action with its `Undo`, one headline, one sentence, one main button. With changed files, the message box is the only raised box of the page and holds that button. Its words come from `internal/uiview/next.go`.
- **Where your work is (right, `--side-width`; below the task under 960px):** four facts (saved, backed up, uploaded, from the team), each with a sign, words, and the button that solves it.
- **Paused:** when another program made a history in the folder, "Saving is paused" is the headline and `Repair the folder` the main button. The four facts say what does not happen meanwhile.
- **After an undo** the line that says so has `Bring them back`. Files that were changed since are asked about below the headline, one group with two choices for each file; what is there now is chosen at first. The button has the number: "Bring back 1 file".
- **Two versions of a file:** the lines of both, with the person's name instead of "GitHub", in two quiet tints and never by colour alone. A file that is settled stays in a list below, with `Look at the result` and `Choose again` until `Finish combining`.
- **To Visual Studio:** `Open in Visual Studio` and `Show the folder` stand below the four facts. With several solutions the page asks which one.
- **What changed (below the task):** one row for each page as Visual Studio knows it, 40 at first, opening in place: "Before" and "Now" for a student, a diff with line numbers from the advanced level up and on Linux.
- **Single Primary Action Rule:** the state decides it, and it stands in the same place in every state. A button under the pointer never becomes another one.
- **Recovery strip (`--bg-recessed`):** only when a session was cut off. Calm copy (*"Nothing has been lost"*). A student sees it on Work until they looked at the copy or closed it.

### D. History
- One list by day (`Today`, `Yesterday`, `23 Dec`): time, person, what happened, and at the right what can be done. Checkpoints are medium, everything else regular. Hairline under the day, none between events. "Everything" or "Only checkpoints".
- A line opens in place, with a chevron at the left of its text: the pages that it changed, whether it is on GitHub, and "Undo with a new checkpoint" where that is the only way. A message over 160 characters is shortened until its line is open.
- `Undo` and `Bring them back` stand at the right of what they act on, and only there where they work now. The copy made before a line is in the opened line.
- **At the right:** copies on this PC, 8 at first, each with its time and what it was made before; in the Linux modes also work areas or branches with ahead/behind counts.
- **Reversibility honesty (Linux modes):** every row labels `LOCAL · REVERSIBLE` or `REMOTE · PUBLISHED`. Published items never offer a casual `Undo`.

### E. Details, and Help
- One column of parts, hairline between them: the name of the part at the left, what it holds at the right. This project, GitHub, how much to show, how it looks (same as the system, light, dark), how Gitbox works here, for support.
- The Linux modes add protections, limits and network, sandboxes taken apart, and `Re-run security check`; for a beginner a summary with `Inspect technical details`.
- **For support:** what happened in this session (zero tokens or credentials logged) and `Copy a report`.
- **Help** opens below the bar in every view, two columns of questions with two sentences each, the shortcuts, and `Copy a report`. Escape closes it.

### F. The End of a Session
- Everything on GitHub: no question. Gitbox makes a last copy and backup, signs out, and the last page says what is where.
- Something only on this PC: one question before anything ends, with the safe way as the main button.
- **Linux modes:** the ledger of what is taken apart, `PENDING` → `DONE` / `SKIPPED` / `FAILED`, marked done only when the page saw it. Offline revocation reports `SKIPPED` in `--state-warn`, never a fake green check mark.

### G. Waiting, Empty, Refused
- Nothing for 0.3s, then the outline of what will come in `--bg-hover`, without shimmer; a sentence after 3s; a way on after 10s.
- Empty: one sentence on what will be here, and the button that brings it.
- Refused: what, is it safe, what next, on `--bg-danger-subtle` with the stop sign. No coloured side bar.

### H. Small Movements
- Only tone, opacity and transform, `--duration-quick` or `--duration-view`, never a loop or a bounce. A press gives way to 98.5%, the check mark of a result grows from 80%, a new headline fades in, a view rises by 4px. With reduced motion nothing moves.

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

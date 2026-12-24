# Repository audit

What Gitbox can do today, how its interface is built, and what a new design may rely on. It is the ground for the other seven documents in this folder. State of the code: `e9c384a`, 24 December 2026.

## 1. In short

- Gitbox already does almost everything a student needs: get a project, save checkpoints, back up by itself, upload, get the latest, combine clashes, undo, recover, and take a project off a shared PC. The gap is not in what it can do. It is in how a person finds it and understands it.
- The engine is unusually careful. A copy is taken before every write, nothing is forced, and every refusal says what happened, whether the work is safe and what to do next. The redesign must keep this and show it better.
- The page was designed for somebody else. The brief in [`docs/ui/DESIGN.md`](../ui/DESIGN.md) describes a "controller for disposable, sandboxed Linux dev sessions" with experts who read "sandbox/cgroup/broker telemetry". Since D-086 the main user is a student with Visual Studio on a shared Windows PC.
- The first minute of a new student happens in a black console window, before the page exists.
- No rewrite is needed. The page is one script, one style sheet and one token file over a clean JSON API. The work is a new structure on the same base, plus a handful of additions in Go.
- Running the real program found twelve defects that reading the code did not make obvious. The most serious are listed in [UX_AUDIT.md](UX_AUDIT.md), section 2.

## 2. How this was studied

| What | How |
|---|---|
| Code | All of `internal/app`, `internal/web` and its assets, `internal/uiview`, `internal/uistate`, the Windows parts of `internal/cli` and `internal/managed`, the start of `internal/tui`, `install.ps1` |
| Decisions | `DECISIONS.md` (D-020 to D-032, D-047 to D-070, D-086), `WINDOWS.md`, `PLAN.md`, `PROGRESS.md`, both guides, the UX addendum, the design spec, the threat model |
| The running program | `gitbox.exe` (build of `8e92bc2`) on Windows 11 with Edge and Visual Studio 2026, on a made-up student project with two fictional students. Every main workflow was run by hand on the page |
| Measurements | Headless Chrome 159 at 360, 768, 1280×800 and 1440 wide: positions, sizes, contrast, keyboard order, high contrast, 200 % text, 320 px |

**Not seen in this study:** the page with a sign-in and unfinished work at the same time (the words were read in the code), a real upload, a real refusal by GitHub, a screen reader, a real Windows contrast theme (it was emulated), the installer, and any real student. Nothing was uploaded to GitHub.

## 3. What Gitbox is

One static Go program with no other parts to install except Git. It works in three modes:

| Mode | System | For whom | Where the work is |
|---|---|---|---|
| **Managed** | Windows 11 | Students with Visual Studio, often on shared lab PCs | A normal folder without `.git`; the history is in Gitbox's own private folder |
| Isolated | Linux | Developers who run unknown code | A sandbox (Bubblewrap, Podman or Docker) |
| Trusted | Linux | Developers with their own editor | An existing repository |

The WAD students use Managed Mode only. This plan is written for them. Isolated and Trusted Mode share the page, so nothing here may break them.

```mermaid
flowchart TB
  subgraph faces[What a person sees]
    C["Console window<br/>first start, first download, codes"]
    W["Web page<br/>internal/web"]
    T["Terminal interface<br/>internal/tui"]
    L["Command line<br/>internal/cli"]
  end
  A["Application layer: internal/app<br/>plans, words, refusals, records"]
  G["Git helper: internal/gitop"]
  R["Copies before each write: internal/recovery"]
  B["Backup, sign-in, projects: internal/managed"]
  V["Visual Studio: internal/vstudio<br/>unsaved files, save them"]
  H["GitHub, through a separate<br/>process that holds the sign-in"]
  C --> A
  W --> A
  T --> A
  L --> A
  A --> G
  A --> R
  A --> B
  A --> V
  B --> H
```

Two properties matter for the design:

1. **Go writes every sentence.** The page, the terminal interface and the command line show the same words from `internal/app`. Better words are written once.
2. **One process serves one project on one address.** The page cannot show other projects, and closing the console window ends everything.

## 4. What exists, and where

State: ● complete · ◐ partly · ○ missing. "Page" is Managed Mode on Windows.

| What a student wants | Engine | Page | Notes |
|---|:-:|:-:|---|
| Choose a project on this PC | ● | ○ | Console only: a numbered list and a typed answer (`internal/cli/home_windows.go:21`) |
| Get a project from GitHub | ● | ○ | Console only: typed `OWNER/REPO`, a folder question, then a code |
| Start a project that is not on GitHub yet | ○ | ○ | Only through an existing, possibly empty, repository on GitHub |
| Bring in a folder that already exists | ○ | ○ | Not supported in Managed Mode; copying files into a downloaded folder works |
| Connect GitHub | ● | ● | Code typed on the phone. Address, code and countdown; no QR picture (P-ADR-12 left for later) |
| Sign out | ● | ● | By button, and by itself on lock, sleep, shutdown or 15 minutes without keys or mouse. GitHub then ends the person's connections on all other PCs too, and Gitbox says so there (D-084 f) |
| See which files changed | ● | ● | Updates by itself about 2 seconds after a save |
| See what changed in them | ◐ | ◐ | New files are never shown; after a refused save nothing is shown (UX-10, UX-04) |
| Save a checkpoint | ● | ● | Needs one sign-in, ever, for the name on it |
| Keep unsaved typing in Visual Studio safe | ● | ● | Listed, saved with one click, and part of the backup |
| Backup without asking | ● | ● | While signed in, at most once a minute, on a branch of its own |
| Know that a teammate shared something | ◐ | ◐ | Only after asking. Every status is "as last fetched" |
| Get the latest | ● | ● | Only moves forward; refuses when both sides have new work |
| Share work (upload) | ● | ● | Never forced |
| Combine clashing work | ● | ● | With GitHub's version of the same branch; whole files, yours, theirs or both |
| Undo changes since the last checkpoint | ● | ● | Chosen files or all; a copy is taken first |
| Bring undone work back | ◐ | ◐ | Only into a new folder; the student copies files by hand |
| Undo an earlier checkpoint, go back to one | ● | ○ | Terminal interface and command line only |
| Look into an earlier checkpoint | ● | ○ | The page lists checkpoints but cannot open one |
| Separate work areas (branches) | ● | ◐ | Listed on the page; starting, switching and deleting are elsewhere |
| Databases in `App_Data` | ● | ● | Copy for GitHub, and the reverse |
| Bring back a backup from another PC | ● | ● | Offered by itself |
| End, and take the project off a shared PC | ● | ● | Removal only when GitHub has everything |
| Install | ◐ | – | Script built, checks a signed list of checksums; no release and no published key yet. For a PC that people share it needs an administrator. `-ForMe` installs without one, for one Windows account |

**Planned, not built:** Windows code signature, MSI, a check for new Gitbox versions, the QR picture, a hosted test of private repositories. **Refused on purpose:** force upload on the page, Git hooks, submodules, LFS, starting programs from the page (D-070), opening a project unasked (`WINDOWS.md` S5).

Nothing in the other documents shows a control for something in the ○ or ◐ rows without saying what must be built first.

## 5. How the page is built

| File | Lines | What it holds |
|---|--:|---|
| `internal/web/assets/app.js` | 1,483 | Everything the page does: one closure, one state object `S`, a small `el()` builder, three views by address (`#workbench`, `#activity`, `#inspector`) |
| `internal/web/assets/app.css` | 202 | All styles, built on tokens |
| `internal/web/assets/tokens.css` | 82 | Colours, type, spacing, motion |
| `internal/web/api.go`, `combine.go` | 2,007 | 29 routes under `/api/`, answers as JSON, events as a stream |
| `internal/web/server.go` | 535 | The local server, its one-time codes and its session |
| `internal/web/testdata/pagecheck.mjs` | 1,105 | Runs the page's script in a stand-in document over 16 situations |

**Navigation.** Three tabs and full-page steps for the first page, ending and removal. **State.** Read from the server after each action and on events; the page never guesses. **Actions.** Every change is `plan` (what will happen) and then `run` with that plan's number, which works once and for ten minutes. **Events.** Server-sent: sign-in, backup, busy, changed, ending. **Dependencies.** None; no build step (D-067).

### What is good about it

- Small enough to read in one sitting, and tested without a browser.
- Text is only ever set as text, so a file name cannot become markup.
- The plan and run pair means that simpler screens need no new safety work.
- The page follows the disk. Nobody has to press "refresh".

### Where it limits the design

- **Redrawing by replacing.** `drawActions` and `drawRail` rebuild their part of the page on every event. That is why a save in Visual Studio takes the keyboard out of the message box (UX-02).
- **One long script.** 1,483 lines in one closure is still workable. A home view, a status block and a history view would push it past 2,500. It should be split into plain script modules first; browsers load those without a build step.
- **Layout by accident.** The panes are meant to scroll, but the page's body only has a minimum height, so the whole page grows and the Save button leaves the screen (UX-01).
- **No shared parts.** Buttons, notes, lists and panels are put together by hand in each function.

## 6. Rules a redesign must respect

| Rule | Where it is enforced | What it means here |
|---|---|---|
| `tokens.css` equals the block in `docs/ui/DESIGN.md` §2, byte for byte | `internal/web/assets_test.go`, `internal/tui/theme/theme_test.go` | Change the spec first, then the file and the terminal theme together |
| No colour, pixel or font name outside the token files | `assets_test.go` | New values become tokens |
| No inline script or style, no `innerHTML`, no other origin | `assets_test.go`, the server's content policy | A QR picture and icons must be files of the page itself |
| Fonts are pinned by checksum | `assets_test.go` | IBM Plex Sans 400/500/600 and Mono 400/600 are what there is |
| Links lead only to `#…` | `pagecheck.mjs` | A link to GitHub needs a decision |
| The page starts no program | D-070 | "Open in Visual Studio" needs a decision, with limits |
| Nothing is opened unasked | `WINDOWS.md` S5 | The next person at this PC may be somebody else |
| Experience levels change words, never safety | D-024 | Hiding a control is never a protection |
| `docs/UI-DESIGN-RULES.md` | Review | No pills, no nested cards, one accent, no decorative motion |

## 7. What each large proposal needs from the code

This is the check that the plan does not promise more than the engine can carry.

| Proposal | Already there | Missing |
|---|---|---|
| One status with a next step | All facts: `Status` (ahead, behind, files, combining), `BackupState`, `EditorState`, sign-in; `standing()` already words this for the console | One function that turns them into headline, sentence and action, in `internal/uiview`, used by all interfaces |
| "Rohan shared 2 checkpoints" without asking | The backup already reads GitHub's branch list each time it runs (`internal/managed/backup_windows.go:562`), quietly and only while signed in | Compare it with the known state and tell the page; author names from the log |
| Save in one step | `plan` and `run` | A mark in the plan's answer, "nothing to decide"; the page then runs it at once |
| Bring undone work back in place | `recovery.Store.ReadBlob`, a copy before every write, `Restore` into a new folder | A new operation that writes chosen files back, after a copy of its own |
| "Copies" a student can recognise | Snapshots with time, branch, reason | The operation and its files are not recorded in the snapshot (`internal/recovery/store.go:99`) |
| Undo a save, get, or combine | `PlanReset`, `PlanRevert`, the activity record | Web routes; a rule for which undo fits which entry |
| Share in one flow | `PlanUpload(fetch)`, `GetLatest`, `PlanCombine`, `Upload` | A flow that looks first, so that the student is not refused twice (UX-14) |
| Projects in the browser | `managed.List`, `standing()`, `download()`; the web server takes its API as one handler | A home handler and page; swapping it for the project's API in the same process |
| Choose from my GitHub projects | GitHub's answer after sign-in is read already to count and check them (`internal/auth/repo.go:114`) | Keep the names and pass them through the sign-in process |
| QR picture for the phone | The address is always `https://github.com/login/device` | One picture file in the page's assets; no library |
| Open in Visual Studio | Gitbox already starts the browser through Windows (`internal/winsys/desktop_windows.go:44`) and talks to a running Visual Studio | A decision that narrows D-070, one fixed operation |
| Notice that Gitbox has stopped | A message for it exists | It appears only when Gitbox answers with an error, not when it is gone (UX-03) |
| Work areas on the page | `PlanSwitch`, `Switch`, `NewBranch`, `DeleteBranch` in `internal/app/branch.go` | Web routes and a view |
| A dark theme | All colours are tokens in one file; no component has a colour of its own | A second value for each colour. `theme_test.go` reads one value per name and must learn to read two |
| A window of its own | The launch file that signs the page in. Tried on 24 December with Edge's `--app`: it works | An icon (Windows shows a globe), an image type in `server.go` (`contentType` knows no PNG or ICO), an exception for one binary file in `assets_test.go`, and the default browser as a way back |
| No console window | The shortcut is made by `install.ps1` | First "start minimised", later a program without a console; own decision |

## 8. Architecture: what to change and what to leave

| Question | Answer | Why |
|---|---|---|
| Does it need a framework or a component library? | **No.** | 1,483 lines, one page, no build step, offline, and a strict content policy. A framework would add a build, a supply chain and a size that none of the found problems asks for |
| Does it need design tokens? | They exist. **Extend them** | Missing: a control border that can be seen, control heights, layers, icon size |
| Does it need shared parts? | **Yes, about twelve small functions** | Button, field, note, status block, fact, file group, changed lines, dialog, menu, step list, empty state, skeleton. Same `el()` style, one file |
| Is the styling approach right? | **Yes.** | Plain CSS on tokens, checked by tests |
| Is state handled well? | Mostly. **Change how it is drawn** | Keep the server as the only truth. Update parts in place and keep the keyboard where it was, instead of replacing them |
| Is the backend enough? | For phases 1 and 2, nearly. Section 7 lists the rest | |
| Are long tasks handled well? | Partly | `busy`, `note` and `signin` events exist. Missing: progress of a download on the page, "still working" after a few seconds, and the notice when Gitbox is gone |
| Is a rewrite justified? | **No.** | Every defect found has a local fix |

## 9. Strengths to keep

1. The three-part refusal: what happened, is the work safe, what next.
2. A copy before every change, and nothing forced, ever.
3. Backup that includes what is not yet saved in Visual Studio, and says plainly who can see it.
4. The GitHub password is never typed on a shared PC, and the sign-in ends when the student leaves.
5. "Save in Visual Studio" from the page, 0.7 seconds in the test.
6. The clash screen: "Yours" and "GitHub" beside each line, "Keep both", and "Go back to before combining".
7. A project leaves a PC only when GitHub has all of it.
8. No sideways scrolling at 320 px or with 200 % text, real headings and labels, text contrast at least 4.5 to 1.

## 10. Risks for the plan

| Risk | Effect | Answer in the roadmap |
|---|---|---|
| The page's tests pin words and structure | Each change touches `pagecheck.mjs` and Go tests | Every task names its tests; words move in one step across interfaces |
| Words are shared with Linux modes and the command line | A change for students shows up elsewhere | Beginner wording is chosen by level and mode, as `Labels` already does |
| Two sessions of work in one repository | Conflicts in `internal/managed` and `internal/web` | Small commits; the home page and the check for new work are separate tasks |
| A calmer page may hide something important | A student misses a warning | Safety facts are always in view; tested with students |
| No signed release exists | Windows warns about the installer | A condition for the pilot, see [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md) |

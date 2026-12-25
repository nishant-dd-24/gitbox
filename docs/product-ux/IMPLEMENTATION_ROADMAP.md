# Implementation roadmap

How the plan becomes a product: 47 tasks in four phases, a pilot with three students, and what comes later. All four phases are built; the pilot is next.

## 1. In short

| Phase | Goal | A student notices |
|---|---|---|
| **1. Make today's page trustworthy** | No defect that hides, loses or misstates work | The Save button is there. What she types stays. The page says when Gitbox is closed |
| **2. One clear workspace** | The new Work view, in the new look, light and dark | She sees what is, what to do, and where her work is |
| **3. Start without help** | From the Start menu to an open project on a page | No black window, nothing to type except one address |
| **4. Work together, and undo** | Sharing without refusals, mistakes that cost one click | "Rohan uploaded 2 checkpoints", "Bring them back" |
| **Pilot** | Three students, in their WAD lectures | |
| **5. Later** | What nobody is stopped without | |

- **Immediate improvements** are phase 1: small, mostly independent, useful even if nothing else is ever built.
- **37 tasks are needed for the pilot (P0), 10 improve it (P1).** The rest is later.
- **No rewrite, no framework, no new dependency.** Why is answered question by question in [REPOSITORY_AUDIT.md](REPOSITORY_AUDIT.md), section 8.
- **Decisions come first.** Section 9 lists what only the owner can decide, with a recommendation, and before which phase.

## 2. How to read a task

The title is the expected outcome. *Do* describes the work, *Files* names where it happens, *Done when* is the acceptance, *Test* says how it is proved.

| | Meaning |
|---|---|
| **P0** | Without it a student in the pilot gets stuck, loses work or trust, or the look is unfinished |
| **P1** | The pilot is better with it and possible without it |
| **Size S** | One or two places, no new route, no new rule |
| **Size M** | Several files, or one new route with its tests |
| **Size L** | A new flow through page, start and engine, or a change to a safety rule |

**Every task is done only when also:**

1. `make check` passes, and from F-09 on the browser check too, in both themes.
2. The view was looked at at 360, 768, 1280×800 and 1440 pixels, with 200 % text, and used once without the mouse.
3. Every new sentence follows the rules in [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md), section 10, and `docs/WINDOWS-GUIDE.md` says the same as the page.
4. If a screen changed: one person who has not seen it does the task while nobody speaks.
5. Linux modes were looked at. They share the parts and must not get worse.
6. If a rule in `docs/DECISIONS.md` changed, the new decision is written there in the same commit.

## 3. Order

```mermaid
flowchart LR
  F02["F-02<br/>typing stays"] --> W01["W-01<br/>script in parts"]
  F04["F-04<br/>true changes"] --> W02["W-02<br/>what comes next"]
  F13["F-13<br/>spec and colours"] --> W03["<b>W-03</b><br/><b>Work</b>"]
  W01 --> W03
  W02 --> W03
  W03 --> W09["W-09 header<br/>W-11 hints"] --> W12["W-12<br/>dark theme"] --> W13["W-13<br/>the last tenth"]
  W03 --> W04["W-04<br/>one press"] --> T02["T-02 share<br/>T-03 get"]
  W03 --> W05["W-05<br/>pages"] --> T05["T-05<br/>clash"]
  W03 --> W07["W-07<br/>results"] --> T04["T-04<br/>bring back"]
  W03 --> S05["S-05<br/>Visual Studio"]
  W01 --> W06["W-06 connect<br/>W-08 finish"]
  W01 --> S01["<b>S-01</b><br/><b>Home</b>"] --> S04["S-04, S-06, S-07,<br/>S-10, S-12"]
```

*The backbone. Work and Home are the two large steps; everything at the right waits for one of them. The other tasks of phase 1 are free. Each task names all that it needs.*

**One after another.** The longest chain of P0 tasks is F-02 → W-01 → W-03 → W-09 → W-12 → W-13. It decides how soon the pilot can begin, so F-02, W-01 and W-03 should never wait for anything else.

**At the same time.** Tasks in different rows touch different files and can run side by side. Tasks in the same row should not, before W-01 least of all, because the page is one file until then.

| Track | Where | Tasks |
|---|---|---|
| Spec and colours | `docs/ui`, `tokens.css`, `internal/tui/theme` | F-13 |
| Page | `internal/web/assets` | F-09, F-01, F-02, F-03, F-05, F-06, F-10, F-11, W-01, W-03, W-04, W-06, W-07, W-09, W-10, W-12, W-13, T-03, T-05, T-06 |
| Words | `internal/app`, texts in `internal/web/api.go` | F-07, F-08, S-06, S-09 |
| Engine | `internal/gitop`, `internal/app`, `internal/uiview`, `internal/recovery`, `internal/managed` | F-04, W-02, W-05, W-11, T-01, T-02, T-04, T-07, T-08 |
| Start | `internal/cli`, `internal/winsys`, `internal/web/server.go`, `install.ps1` | F-12, W-08, S-01, S-03, S-04, S-05, S-07, S-08, S-10, S-11, S-12, S-13 |
| Sign-in | `internal/courier`, `internal/auth` | S-02 |

The rows Words and Engine both work in `internal/app`, but in different files. Independent from the first day: F-13, F-09, F-04, F-12, and any one of the page tasks.

## 4. Phase 1: make today's page trustworthy

Nothing on the page is wrong, hidden or lost any more. The layout stays; only sizes, edges and colours change. F-13 and F-09 come first, because the others build on the tokens and are proved by the check.

**Built on 24 December 2026.** Looked at in Chrome on Linux and in Edge on the Windows test PC, in both themes, from 360 pixels up. Still open:

- Rule 4 of section 2: nobody who has not seen it has tried it yet. The word test and the first rehearsal of [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md) do that.
- The buttons keep their old words (Save checkpoint, Upload, Sign in to GitHub, End session) until the word test.
- F-01 went further than written: the message and the button stand above the list of files at every size, not only in low windows.
- F-12: what is being typed is kept in Gitbox's memory during a break, never in the browser, which the next student may use.
- The real run showed one more defect: ending waited up to five minutes while the sign-in code was shown. Mended in `internal/managed`, with a test.
- Not tried: a screen reader, a real Windows contrast theme (both were emulated or checked by rule only), and the check in CI.

| Task | Outcome | Priority | Size | Needs | Solves |
|---|---|---|---|---|---|
| F-09 | A check in a real browser finds what the present tests cannot see | P0 | M | – | – |
| F-13 | The new direction is the spec, and its colours and sizes are in the program | P0 | S | – | UX-45 |
| F-01 | The Save button is on the first screen | P0 | S | – | UX-01 |
| F-02 | What is being typed stays, whatever happens on the disk | P0 | M | – | UX-02, UX-38 |
| F-03 | The page says within ten seconds that Gitbox is closed | P0 | S | – | UX-03 |
| F-04 | What changed is always true | P0 | M | – | UX-04, UX-10 |
| F-05 | Text and controls have the size they were designed for | P0 | S | F-13 | UX-21 |
| F-06 | Edges and focus can be seen in every theme | P0 | S | F-13 | UX-24, UX-34 |
| F-07 | Every sentence on a student's page is true, and none needs Git | P0 | M | – | UX-05, UX-20, UX-29, UX-40 |
| F-08 | Every refusal has a button that leads on | P0 | M | F-02 | UX-12, UX-13, UX-36 |
| F-10 | She learns before finishing what would stay on this PC | P0 | S | – | UX-09 |
| F-11 | The first page asks nothing | P0 | S | – | UX-18 |
| F-12 | The page stays open while she uses the PC, and one click opens it again | P0 | M | – | UX-17, UX-23, UX-41, UX-42 |

**F-09 · A check in a real browser finds what the present tests cannot see**
P0, size M. Needs nothing.
- *Do:* A small Node script without packages opens the page in an installed Chrome or Edge, through the browser's own remote control. It uses made-up projects like the 16 scenes of `pagecheck.mjs`. Sizes 360, 768, 1280×800 and 1440 wide, 640×400 at double size for 200 % text, light and dark, emulated high contrast. It is written first, so that the defects below turn from red to green one by one.
- *Files:* new `internal/web/testdata/browsercheck.mjs`, new `internal/web/browser_test.go` beside `page_test.go`, `.github/workflows/ci.yml`
- *Done when:* On today's code it fails for UX-01, UX-02, UX-03, UX-21, UX-24 and UX-34, and names view, size and element. It ends within a minute. Without a browser it is skipped with a clear line; CI must have one.
- *Test:* It is the test. Prove each of the six checks by breaking the page on purpose once.

**F-13 · The new direction is the spec, and its colours and sizes are in the program**
P0, size S. Needs nothing. Solves UX-45.
- *Do:* Put the new brief and the token block of [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) (sections 2 and 3) into the spec, then into `tokens.css` and the terminal's theme. `index.html` gets `data-theme="light"`: the dark values are there and tested, but no student sees a half-finished dark page before W-12. The four old names stay until their last user is gone.
- *Files:* `docs/ui/DESIGN.md` sections 1, 2 and 4, `internal/web/assets/tokens.css`, `internal/tui/theme/tokens.go`, `theme_test.go`, `docs/DECISIONS.md`
- *Done when:* `make check` passes. The theme test reads both values of a colour, holds every pair at 4.5 to 1 in both themes and field edges at 3 to 1, and has no exception for warnings any more. The Linux views and the terminal interface were looked at.
- *Test:* `assets_test.go` (unchanged), `theme_test.go` (extended), pictures from F-09.

**F-01 · The Save button is on the first screen**
P0, size S. Needs nothing. Solves UX-01.
- *Do:* Give the body the height of the window, so that the file list and the changes scroll in their own panes as the design meant. In windows lower than 640 pixels the whole page scrolls instead, with the message box above the list.
- *Files:* `internal/web/assets/app.css` (`body` at line 5, `.split`, `.rail`, `.composer`)
- *Done when:* At 1280×800, 1366×768 and 1440×900, with 0, 8 and 100 changed files, the button is fully visible without scrolling. At 200 % text it comes before the list.
- *Test:* F-09. By hand once in Edge beside Visual Studio.

**F-02 · What is being typed stays, whatever happens on the disk**
P0, size M. Needs nothing. Solves UX-02, UX-38.
- *Do:* `drawActions` and `drawRail` build their parts once and then change only what changed: number, label, a row more or less. Rows are recognised by their path. The field that has the keyboard is never replaced. When a view changes, the keyboard goes to its heading.
- *Files:* `internal/web/assets/app.js` (`loadStatus`, `drawRail`, `drawActions`, `drawReview`)
- *Done when:* With the cursor in the message box, ten files saved in a row lose no letter and do not move the cursor. The same holds in the review's box and with the keyboard on a file row.
- *Test:* `pagecheck.mjs`: a "changed" event during typing. F-09: real typing while events arrive.

**F-03 · The page says within ten seconds that Gitbox is closed**
P0, size S. Needs nothing. Solves UX-03.
- *Do:* When the event stream breaks, ask Gitbox directly after 3 and 6 seconds. Without an answer show the closed band above everything and make the rest inert, so that no old status can be read as true. When Gitbox answers again, the band goes and the state is read anew.
- *Files:* `internal/web/assets/app.js` (`openEvents`, `drawBusy`), `index.html`, `app.css`
- *Done when:* With `gitbox.exe` ended in the task manager, every view shows the band within ten seconds. It names the time of the last backup. After the PC has slept, a Gitbox that answers causes no false alarm.
- *Test:* `pagecheck.mjs` with an event source that stays "connecting" (its stand-in only knows "closed" today). F-09 with the server stopped.

**F-04 · What changed is always true**
P0, size M. Needs nothing. Solves UX-04, UX-10.
- *Do:* Compare with the last checkpoint, not with the staging area. Show new files with their content, all lines new, under the present size limits. Ask for the name before staging anything, and put the staging area back exactly as it was after any refusal. Not with a reset: an expert may have staged on purpose.
- *Files:* `internal/app/app.go` (`Changes`, as `planCheckpoint` already does with `Rev: "HEAD"`), `internal/gitop/inside.go` (`diff`, `stage`, `commit`), `internal/web/api.go` (`diff`), `app.js` (`loadDiff`)
- *Done when:* After a refused save the page shows what it showed before, and `git status` is the same byte for byte. A new file of 200 lines is shown. A project without any checkpoint shows all files as new.
- *Test:* `internal/gitop/gitop_test.go`: a refused commit with new, changed, deleted and renamed files. `internal/web/api_test.go`: the diff after staging, and a new file.

**F-05 · Text and controls have the size they were designed for**
P0, size S. Needs F-13. Solves UX-21.
- *Do:* The root goes to 100 %, the body takes `--text-base`, controls take the height tokens. Nothing stays under 13 pixels.
- *Files:* `internal/web/assets/app.css` (`html` at line 4, controls), `login.css`
- *Done when:* Measured on every view: sentences 16, buttons 15 in 36, nothing under 13. With the browser's text size at "large" everything grows.
- *Test:* F-09 measures the sizes.

**F-06 · Edges and focus can be seen in every theme**
P0, size S. Needs F-13. Solves UX-24, UX-34.
- *Do:* Focus is an outline, not a shadow. Fields use `--border-strong`, buttons `--border-soft`. Rules for forced colours as in [ACCESSIBILITY_STRATEGY.md](ACCESSIBILITY_STRATEGY.md) section 3. A check box can be clicked on its whole row.
- *Files:* `internal/web/assets/app.css` (`:focus-visible` at line 42, `select, input, textarea`, `.ledger nav`), `login.css`
- *Done when:* In emulated high contrast all 16 stops show the focus, today 2 do. Field edges have at least 3 to 1.
- *Test:* F-09. A line in `assets_test.go` that refuses `outline: none`.

**F-07 · Every sentence on a student's page is true, and none needs Git**
P0, size M. Needs nothing. Solves UX-05, UX-20, UX-29, UX-40.
- *Do:* Apply the word list of [PRODUCT_UX_STRATEGY.md](PRODUCT_UX_STRATEGY.md) section 5 for the beginner level in Managed Mode. Replace the promise of a "recovery strip" by the exact way to the copy, until T-04 makes it a button. Hide the work areas that cannot be used on the page. "Nothing has been lost" loses its warning colour.
- *Files:* `internal/app/` (`catalog.go`, `problem.go`, `sync.go`, `backup.go`, `checkpoint.go`), `internal/web/api.go` (`opTitles`, the review functions), `combine.go`, `docs/WINDOWS-GUIDE.md`
- *Done when:* A test walks through every review, result and refusal the page can receive at this level and finds none of the forbidden words. Everything a sentence points to exists. The guide uses the same words. The other levels and Linux read as before.
- *Test:* New table test over all texts in `internal/web/api_test.go`; the same word list in `pagecheck.mjs`.

**F-08 · Every refusal has a button that leads on**
P0, size M. Needs F-02. Solves UX-12, UX-13, UX-36.
- *Do:* Refusals already carry a kind in Go (`ProblemSignIn`, `ProblemNoIdentity`, `ProblemEditor`, `ProblemNetwork` and others). Send with it the action that solves it: connect, save in Visual Studio, get, combine, try again. The page offers that action. The typed message stays, also the one from the review's box. After connecting, the waiting action goes on by itself, once, if nothing has changed meanwhile.
- *Files:* `internal/app/problem.go`, `internal/web/api.go` (`problemJSON`, `fail`), `app.js` (`problem`, `nextStep`, `drawReview`)
- *Done when:* No name, not connected, not saved in Visual Studio, no internet: each has its button. A message survives a refusal, a pause and a change of view. A save that asked her to connect is done after connecting, without a second press.
- *Test:* `api_test.go`: one case for each kind. `pagecheck.mjs`: message kept, action continued, not continued after a change.

**F-10 · She learns before finishing what would stay on this PC**
P0, size S. Needs nothing. Solves UX-09.
- *Do:* Ask for the state of the work before the session ends, not after. If something is only on this PC, that is the headline, and the main button is the safe way.
- *Files:* `internal/web/api.go` (`end` without confirmation), `app.js` (`askEnd`), `internal/cli/backup_windows.go` (`onGitHub`)
- *Done when:* Not connected with changes: "Your work is only on this PC", with "Connect GitHub and back up" as the main button and "Finish anyway" beside it. With everything on GitHub there is no question. The last page never contains a warning that was not on the page before.
- *Test:* `api_test.go`: ending unconfirmed in four states. `pagecheck.mjs`: the order of the buttons.

**F-11 · The first page asks nothing**
P0, size S. Needs nothing. Solves UX-18.
- *Do:* In Managed Mode Gitbox starts with the beginner level and goes straight to the work. The choice moves to Details.
- *Files:* `internal/web/assets/app.js` (`route`, `drawPreflight`), `internal/cli/uimanaged_windows.go` (`LevelChosen`)
- *Done when:* Opening a project shows Work at once. Linux still shows its check of the sandbox.
- *Test:* `pagecheck.mjs` for both modes, `internal/cli/managed_windows_test.go`.

**F-12 · The page stays open while she uses the PC, and one click opens it again**
P0, size M. Needs nothing. Solves UX-17, UX-23, UX-41, UX-42.
- *Do:* In Managed Mode the page's session lasts as long as somebody uses the PC, by the same measure as the sign-out (`whileIdle`). If it ends, the sign-in page says "This page took a break" with "Open it again". Gitbox then makes a new launch file and opens it, as at the start; no secret goes through the page. A code for the page is printed only if no browser opened. It is called "page code" and has another form than GitHub's. `--help` on Windows and Ctrl-C get friendly words.
- *Files:* `internal/web/server.go` (`Idle`, `watchIdle`, `login`, `issue`), `login.html`, `internal/cli/webserve.go` (`NewCode`), `signout_windows.go`, `run_windows.go`, `docs/DECISIONS.md` (D-068)
- *Done when:* 90 minutes in Visual Studio without touching the page, and it is still open. After an absence one click brings it back, with what was typed. The word "terminal" appears nowhere on a student's page. Linux keeps its 30 minutes.
- *Test:* `server_test.go` with a set clock: use elsewhere, absence, opening again, a foreign page that asks for it. `uiweb_test.go`: which lines the console prints.

## 5. Phase 2: one clear workspace

The heart of the product: one place that says what is, what comes next and where the work is. From here on every view is made in both themes at once.

**Built on 24 December 2026.** Every view was looked at in Chrome on Linux, in both themes, from 320 to 1440 pixels, at 200 % and in an emulated contrast theme, and the real program was used on Linux and in Edge on the Windows test PC. Different from what is written below, or still open:

- The buttons keep their old words (Save checkpoint, Upload, Get latest, Sign in to GitHub, End session) until the word test, and nobody who has not seen the page has tried it yet.
- W-07: "Undo" beside a result, and in History, exists for the newest checkpoint only. Getting the latest, combining and undone changes follow with T-04.
- W-08: taking the project off the PC is offered in Details and in the question on leaving, not after an end without a question.
- W-05: files open one page at a time; there is no view with the changes of all files.
- W-10: no "Cancel" after 10 seconds. An upload or a download of changes ends as a whole; "Cancel" comes with the first download on the page (S-07).
- W-06 has a consequence: the page does not ask for the sign-in by itself any more when it opens. The first button on Work does.
- W-02: the terminal interface does not use the new sentences yet.
- W-13: the owner and an experienced developer have still to go through every view. No phone's camera has read the QR picture from a screen; a program has.
- Not tried: a screen reader, a real Windows contrast theme, and the check in CI.

| Task | Outcome | Priority | Size | Needs | Solves |
|---|---|---|---|---|---|
| W-01 | The page's script is in parts that can be changed separately | P0 | M | F-02 | – |
| W-02 | One function says what is and what comes next | P0 | M | F-04 | UX-08, UX-11 |
| W-03 | Work shows the task at the left and four facts at the right | P0 | M | W-01, W-02, F-13 | UX-01, UX-08, UX-11 |
| W-04 | Saving takes one press | P0 | M | W-03, F-08 | UX-13, UX-22 |
| W-05 | What changed reads like the project, not like a patch | P0 | L | F-04, W-03 | UX-19, UX-32, UX-38 |
| W-06 | Connecting is three steps, with a picture to scan | P0 | M | W-01 | UX-16 |
| W-07 | Every result says what comes next | P0 | S | W-03 | UX-26 |
| W-08 | Finishing signs out and says what is where | P0 | M | F-10, W-01 | UX-09 |
| W-09 | Header, three places, titles and help | P0 | M | W-03 | UX-33, UX-39, UX-43 |
| W-10 | Waiting, empty and broken states are designed | P1 | M | W-01 | UX-35 |
| W-11 | Hints come once, for the person and not for the PC | P0 | M | W-03 | UX-18 |
| W-12 | The dark theme is as good as the light one | P0 | S | W-03, W-09, W-11 | UX-45 |
| W-13 | The last tenth: small movements and an eye for detail | P0 | M | W-03, W-04, W-05, W-06, W-07, W-08, W-09, W-12 | UX-45 |

**W-01 · The page's script is in parts that can be changed separately**
P0, size M. Needs F-02.
- *Do:* Split `app.js` into script modules that the browser loads itself: calls and events, shared parts, one file for each view, routing. Nothing changes for the user. Do it in one go, while nobody else works on the page.
- *Files:* `internal/web/assets/` (`app.js` becomes about eight files), `index.html`, `pagecheck.mjs`, `assets_test.go`
- *Done when:* No file has more than 400 lines. The tests for markup, raw values and foreign addresses cover every script file. No build step, no new dependency.
- *Test:* All present tests, unchanged in what they expect. F-09.

**W-02 · One function says what is and what comes next**
P0, size M. Needs F-04. Solves UX-08, UX-11.
- *Do:* A pure function in Go takes the known facts and returns state, headline, sentence, main action, other actions and the four facts: the table in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md) section 3. The page, the list of projects (`standing()`) and the terminal interface use it. Names of people come from the checkpoints (`gitop.Commit.Author`).
- *Files:* new `internal/uiview/next.go` with tests, `internal/web/api.go` (`status`, `state`), `internal/cli/standing_windows.go`
- *Done when:* Every combination of facts gives exactly one state. No sentence has more than 20 words or a forbidden word. "Backed up" never appears without its time. What is not known is said to be not known.
- *Test:* A table test with one case for each row of the table and each reason why a connection ended; a test over all combinations.

**W-03 · Work shows the task at the left and four facts at the right**
P0, size M. Needs W-01, W-02, F-13. Solves UX-01, UX-08, UX-11.
- *Do:* Build the view of [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) sections 6.1 to 6.4 from shared parts: headline, message box, checklist, rows. It changes in place. A main button does not change while the pointer is on it. A new headline is read out once.
- *Files:* the new `work.js` and `parts.js`, `app.css`
- *Done when:* It looks like the pictures `p1` to `p4` and `p11`, in both themes. The main button ends within the first 310 pixels at 1280×800. The order is the same at every width.
- *Test:* `pagecheck.mjs`: one scene for each of the 12 states. F-09 at all sizes, with pictures to look at.

**W-04 · Saving takes one press**
P0, size M. Needs W-03, F-08. Solves UX-13, UX-22.
- *Do:* The answer to `plan` lists what has to be decided. If the list is empty, the page runs the plan at once. If not, the review appears once, with the reason at the top. Ctrl+Enter saves; Ctrl+S goes to the message box. An empty box takes the suggestion.
- *Files:* `internal/web/api.go` (`plan`, `review`), `work.js`
- *Done when:* Eight changed files and nothing special: one press, done within a second. Not saved in Visual Studio, a page only half chosen, a very large file: one question each, with the solution as its button.
- *Test:* `api_test.go`: the list for each case, and an empty one. `pagecheck.mjs`: no review when nothing is to decide; the plan still works only once.

**W-05 · What changed reads like the project, not like a patch**
P0, size L. Needs F-04, W-03. Solves UX-19, UX-32, UX-38.
- *Do:* Go groups files into pages as Visual Studio shows them and says what happened to each: "New", "2 places". A row opens in place with Before and Now. The suggestion for the message uses the rows ("Register page, Events page"). Leaving out works by row. Advanced and expert levels see the diff as today.
- *Files:* new `internal/app/pages.go`, `internal/app/checkpoint.go` (`suggest`), `internal/web/api.go` (`status`, `diff`), `work.js`
- *Done when:* The table in [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) section 6.5 holds for Web Forms, MVC and Razor projects. Unknown files appear under their own name. No `@@`, `index` or `+++` at the beginner level. 200 files stay quick. The list is one stop for the keyboard.
- *Test:* A table test with real file lists of three kinds of projects, names with spaces, Hindi and Urdu, 120 characters. F-09 opens a row with the keyboard.

**W-06 · Connecting is three steps, with a picture to scan**
P0, size M. Needs W-01. Solves UX-16.
- *Do:* A view of its own: the QR picture for GitHub's fixed address, the code, minutes instead of seconds, "Get a new code", "Not now". A returning student sees one line instead. Afterwards "Connected as asha-k", and what was waiting goes on. If the connection ended, the page says why: away for 15 minutes, Windows locked, or finished on another PC (D-084 f).
- *Files:* `index.html` (one inline picture in a `<template>`), `connect.js`, `internal/web/api.go` (`ShowSignIn`, `backupSignIn`, `signInLater`), `internal/cli/signout_windows.go`
- *Done when:* An Android phone and an iPhone read the picture from 40 centimetres, in both themes. An expired code is never visible. One press gives a new one. Every reason for an ended connection has its sentence.
- *Test:* The picture is pinned by checksum, like the fonts. `pagecheck.mjs`: time runs out, new code, each reason. By hand: two phones.

**W-07 · Every result says what comes next**
P0, size S. Needs W-03. Solves UX-26.
- *Do:* A finished action leaves one line with the student's own words and, where possible, "Undo". The headline then shows the next step. "Back to changes" goes.
- *Files:* `work.js`, `internal/web/api.go` (the `run` functions return a result instead of lines)
- *Done when:* After saving, getting, sharing, undoing and combining there is always a next step on the screen. The line stays until the next change.
- *Test:* `pagecheck.mjs`: the state after each action.

**W-08 · Finishing signs out and says what is where**
P0, size M. Needs F-10, W-01. Solves UX-09.
- *Do:* "Finish and sign out" as in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md) section 4: a last backup, the sign-out, one page that says what is on GitHub and what is not. It mentions that Gitbox on her other PCs asks to connect again. On a shared PC it offers to remove the project.
- *Files:* `finish.js`, `internal/web/api.go` (`end`, `remove`), `internal/cli/backup_windows.go` (`finish`, `lastly`), `signout_windows.go` (`signOff`)
- *Done when:* With everything on GitHub: one press, no question, a clear end within the time of the last backup. Without internet it says what stays here and until when to come back.
- *Test:* `signout_windows_test.go`, `api_test.go`, `pagecheck.mjs` for four endings.

**W-09 · Header, three places, titles and help**
P0, size M. Needs W-03. Solves UX-33, UX-39, UX-43.
- *Do:* Project name, Work, History, Details, Help, account, "Finish and sign out". The window's title carries the state. Help holds the four explanations, the shortcuts and "Copy a report". The mode, the sandbox words and the level move to Details; Linux modes keep theirs in view. Old addresses lead to the new places.
- *Files:* `index.html`, `main.js`, `details.js`, `app.css`
- *Done when:* One row from 768 pixels up, two below. The title reads "8 files to save, CampusEvents". "Skip to the next step" is the first stop. Help stands at the same place in every view.
- *Test:* `pagecheck.mjs`: titles, old addresses, order of stops. F-09 at 360.

**W-10 · Waiting, empty and broken states are designed**
P1, size M. Needs W-01. Solves UX-35.
- *Do:* The table in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md) section 7: outlines after 0.3 seconds, a sentence after 3, progress with "Cancel" after 10, one sentence and one button for empty places.
- *Files:* `parts.js` and every view, `internal/web/api.go` (what is being done, for the sentence)
- *Done when:* Every view was seen in all its states. Nothing blinks when an answer comes within 0.3 seconds.
- *Test:* `pagecheck.mjs` with slow, empty and failing answers.

**W-11 · Hints come once, for the person and not for the PC**
P0, size M. Needs W-03. Solves UX-18.
- *Do:* Four hints, one at a time, each when its situation first arises. Hints seen, level and theme are kept for each GitHub account, because a lab PC has one Windows account for everybody. Without a connection the page is that of a beginner.
- *Files:* `internal/uistate/uistate.go`, `internal/cli/uimanaged_windows.go`, `uisettings.go`, `work.js`
- *Done when:* Two accounts on one Windows account do not influence each other. The file holds the account's number and the choices, nothing else. A hint goes when its step is done.
- *Test:* `uistate_test.go`: two accounts, none, a damaged file. `pagecheck.mjs`: never two hints.

**W-12 · The dark theme is as good as the light one**
P0, size S. Needs W-03, W-09, W-11. Solves UX-45.
- *Do:* Remove the fixed light theme, so that the page follows Windows. Details offers "Same as Windows, light, dark". The server writes the choice into the page it sends, so that nothing flashes.
- *Files:* `index.html`, `internal/web/server.go` (`asset`), `details.js`, `login.html`
- *Done when:* Every view was looked at in both themes side by side at four widths, the sign-in page and the Linux views too. Scroll bars and system controls follow. The QR picture can be read in the dark theme.
- *Test:* F-09 in both themes. `server_test.go`: the choice is in the page.

**W-13 · The last tenth: small movements and an eye for detail**
P0, size M. Needs W-03, W-04, W-05, W-06, W-07, W-08, W-09, W-12. Solves UX-45.
- *Do:* The small movements of [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) section 7, and the eight checks of its section 12 for every view. Collect what is found in one list and work it off.
- *Files:* `app.css`, `parts.js`
- *Done when:* The list is empty. The owner and one experienced developer have gone through every view and name nothing that looks unfinished. With reduced motion nothing moves.
- *Test:* F-09 writes one sheet with every view, state, width and theme, to be looked at as a whole.

**After phase 2: first rehearsal** with two people from outside the pilot group, on a prepared PC. See [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md), section 3.

## 6. Phase 3: start without help

From the Start menu to an open project on a page. S-02 is the only task that changes how the sign-in is protected. It is P1 on purpose: with S-04 the pilot does not depend on it.

**Built on 24 December 2026.** Used by hand on the Windows test PC (Windows 11, Edge, Visual Studio 2022 and 2026), and looked at in Chrome on Linux in both themes, from 360 to 1440 pixels. The decisions are in D-088. Different from what is written below, or still open:

- S-02: a sign-in is good for one project. Somebody who stops a download and chooses another project signs in once more; the page says why. A mistyped address costs nothing.
- S-02, S-03: a sign-in at the real GitHub was done on 25 December on the Windows test PC, from Home to the end of the session: the code, a code that ran out, the account's list, a project that the account cannot reach with the message for its owner (S-06), and the sign-out, which GitHub confirmed. The only project on the list was on the PC already, so choosing one from the list and downloading it were tried only against the stand-in.
- S-03: with an OAuth app instead of a GitHub App there is no list, only the address.
- S-05: "Open in Visual Studio" stands below the four facts and is never the main button.
- S-06: the message has a link for the owner only if `auth.app` is in the configuration.
- S-09: the steps are on Home and in the guide. Nobody has gone through them with a real project yet.
- S-13: the way back to the default browser was tried by a test that has no Edge, and one in which nobody uses the window, not on a PC without Edge or with a policy. 200 % scaling was looked at in the page, not in the window.

| Task | Outcome | Priority | Size | Needs | Solves |
|---|---|---|---|---|---|
| S-01 | Gitbox opens with a page, not with a question in a black window | P0 | L | W-01, W-02 | UX-06, UX-07 |
| S-02 | She connects before she chooses a project | P1 | L | S-01, W-06 | UX-07 |
| S-03 | She chooses her project from a list | P1 | M | S-02 | UX-07 |
| S-04 | Or she pastes the address of the project | P0 | S | S-01 | UX-07 |
| S-05 | From the page into Visual Studio | P0 | M | W-03 | UX-11 |
| S-06 | When a project does not let Gitbox in, she gets a message to send | P0 | S | S-04 | UX-36 |
| S-07 | The console explains itself and keeps out of the way | P0 | S | S-01 | UX-06 |
| S-08 | Visual Studio's own Git menu does no harm | P1 | M | W-11 | UX-37 |
| S-09 | A way in for a project that is not on GitHub yet | P1 | S | S-01 | UX-25 |
| S-10 | Opening Gitbox again brings back the page | P0 | M | S-01, F-12 | UX-44 |
| S-11 | On her own PC she connects without the phone | P1 | S | W-06 | UX-16 |
| S-12 | A download shows how far it is and can be stopped | P0 | M | S-01 | UX-35 |
| S-13 | Gitbox has a window and an icon of its own | P1 | M | W-09, S-10 | UX-45 |

**S-01 · Gitbox opens with a page, not with a question in a black window**
P0, size L. Needs W-01, W-02. Solves UX-06, UX-07.
- *Do:* Home as in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md) section 4. The web server starts before a project is chosen and serves Home; when one is opened, the same address serves its page. Opening and downloading report to the page. Nothing is opened unasked (`WINDOWS.md` S5).
- *Files:* `internal/cli/home_windows.go`, `uimanaged_windows.go`, `webserve.go` (`serveWeb`), `managed_windows.go` (`openManaged`, `download`), new `internal/web/home.go`, new `home.js`
- *Done when:* From the Start menu to a page in 3 seconds; the rows fill as the projects are read. Opening a project leads to Work in the same window, without a second sign-in to the page. A project that cannot be read says so on its own row. `gitbox OWNER/REPO`, `--no-open` and the console way still work.
- *Test:* `home_windows_test.go`, `server_test.go` (a plan from before does not work after the change), `pagecheck.mjs` with 0, 1 and 12 projects. In the Windows VM once.

**S-02 · She connects before she chooses a project**
P1, size L. Needs S-01, W-06. Solves UX-07.
- *Do:* Today the process that holds the sign-in is made for one project from its first moment (`courier/serve.go`, `open`). Change the order: sign in, list the projects she can reach, bind to one of them once and for good. This needs a note of its own first: what the sign-in can reach in between, what happens if nothing is chosen, and that a sign-in for a public project is then no longer limited to that project by GitHub, only by Gitbox.
- *Files:* `internal/courier/messages.go`, `serve.go`, `internal/auth/device.go`, `repo.go`, `internal/managed/github_windows.go`, `docs/THREAT_MODEL.md`, `docs/DECISIONS.md`
- *Done when:* Binding works once and never for a second project. Every request for another project is refused, before and after. The threat model says what changed.
- *Test:* Courier tests against the stand-in for GitHub: order, second binding, 0, 1 and 250 projects, names with control characters.

**S-03 · She chooses her project from a list**
P1, size M. Needs S-02. Solves UX-07.
- *Do:* The answer that Gitbox already reads to check the sign-in contains the names and drops them (`auth/repo.go`, `Reach`). Keep them. Show projects that are on this PC first, the others with "Get". From ten projects on there is a field to filter.
- *Files:* `internal/auth/repo.go`, `internal/courier/`, `home.js`
- *Done when:* With one project it is one press. An empty list explains itself and offers the message of S-06.
- *Test:* `internal/auth` tests with several pages of answers; `pagecheck.mjs` with 0, 1 and 250.

**S-04 · Or she pastes the address of the project**
P0, size S. Needs S-01. Solves UX-07.
- *Do:* One field: "Address of the project on GitHub", with one line on where to find it. It takes every form that `repoIn` accepts today, also a link to a file. The folder is chosen by Gitbox and shown afterwards. Until S-03 exists this is the way for new projects, and it stays for public ones.
- *Files:* `internal/cli/home_windows.go` (`repoIn`), `internal/web/home.go`, `home.js`
- *Done when:* A link copied from the browser's address bar works. A typing mistake is named, with what she typed. No folder question.
- *Test:* `TestRepoIn` with more forms; `pagecheck.mjs`.

**S-05 · From the page into Visual Studio**
P0, size M. Needs W-03. Solves UX-11.
- *Do:* "Open in Visual Studio" and "Show the folder". Gitbox chooses the solution itself; the page sends only the wish. Visual Studio is found through its installer's records and not through the file type, which may belong to another program. If the project is already open, its window comes to the front. Several solutions: a short choice. None: the folder.
- *Files:* new `internal/winsys/open_windows.go`, `internal/vstudio/`, `internal/web/api.go`, `docs/DECISIONS.md` (narrows D-070)
- *Done when:* Visual Studio 2022 and 2026 open the right solution, also from a path with spaces and Hindi letters. No text from the page reaches a command line. Without Visual Studio, "Show the folder" is the main button.
- *Test:* Choosing the solution: a table test. Refusing extra input: `api_test.go`. In the Windows VM with both versions.

**S-06 · When a project does not let Gitbox in, she gets a message to send**
P0, size S. Needs S-04. Solves UX-36.
- *Do:* A private project is only reachable if its owner has allowed Gitbox there. Say who has to do what, and offer the message to copy: which app, which project, where to press.
- *Files:* `internal/managed/github_windows.go` (`Plain`, which says "Your teacher or the repository's owner can tell you" today), `home.js`, `connect.js`
- *Done when:* Each reason GitHub gives has its own sentence and one action. Nothing ends in "ask your teacher" alone.
- *Test:* `github_windows_test.go`: not allowed, not found, another account.

**S-07 · The console explains itself and keeps out of the way**
P0, size S. Needs S-01. Solves UX-06.
- *Do:* Two friendly lines instead of addresses, codes and file paths. The shortcut starts it minimised. If no browser opens, the console comes to the front and says what to do.
- *Files:* `internal/cli/webserve.go`, `install.ps1` (the shortcut, near line 202), `internal/winsys/`
- *Done when:* A student who sees the window reads "Gitbox is running. Closing this window closes Gitbox." and nothing technical. The full lines appear with `--no-open`.
- *Test:* `uiweb_test.go` for the lines. The installer in the Windows VM.

**S-08 · Visual Studio's own Git menu does no harm**
P1, size M. Needs W-11. Solves UX-37.
- *Do:* One hint that she does not need that menu. If it has created a second repository in the folder, "Repair the folder" moves it aside into Gitbox's own place. Nothing is deleted, and it first says whether that repository holds checkpoints of its own.
- *Files:* `internal/managed/` (where the second repository is noticed), `internal/web/api.go`, `work.js`
- *Done when:* After one press saving and backup go on, without the Explorer. What was moved can be brought back.
- *Test:* `internal/managed` tests: an empty second repository, one with checkpoints, files in use.

**S-09 · A way in for a project that is not on GitHub yet**
P1, size S. Needs S-01. Solves UX-25.
- *Do:* "How to begin" on Home: four short steps through what works today, an empty project on GitHub, get it, copy the files in, save a checkpoint.
- *Files:* `home.js`, `docs/WINDOWS-GUIDE.md`
- *Done when:* Somebody who has only a Visual Studio folder gets to the first checkpoint with these four steps.
- *Test:* By hand once, with a real folder. In the rehearsal.

**S-10 · Opening Gitbox again brings back the page**
P0, size M. Needs S-01, F-12. Solves UX-44.
- *Do:* A second start shows Home, because she may want another project. One that is open already stands first, with "Show it" as the main button. Home finds that Gitbox through its runtime folder and asks it to open its page again; it does what it does at the start, with a new launch file. The second start then ends itself. A Gitbox that shows only Home is asked to show it again.
- *Files:* `internal/runtimedir/`, `internal/cli/webserve.go`, `internal/web/server.go`, `internal/managed/runner_windows.go` (`ErrInUse`)
- *Done when:* Tab closed, Start menu, "Show it", and the page is back, with what was typed. Only one console is left. Two projects can be open at once, as today.
- *Test:* `uiweb_test.go`: second start with a living, a dead and a hanging first one.

**S-11 · On her own PC she connects without the phone**
P1, size S. Needs W-06. Solves UX-16.
- *Do:* "This is my own PC" copies the code and opens GitHub's page in the browser, through Gitbox and not through a link. One sentence says why not on a shared PC: the browser stays signed in to GitHub.
- *Files:* `connect.js`, `internal/web/api.go`, `internal/winsys/desktop_windows.go`
- *Done when:* Nothing has to be copied by eye. The address is fixed in the program; the page cannot send another one.
- *Test:* `api_test.go`: any address in the request is refused.

**S-12 · A download shows how far it is and can be stopped**
P0, size M. Needs S-01. Solves UX-35.
- *Do:* The amount is known already (`GitHub.Progress`, printed in the console today). Send it to the page, with "Cancel".
- *Files:* `internal/cli/managed_windows.go` (`download`), `internal/web/home.go`, `home.js`
- *Done when:* 300 MB on a slow line: the number moves, cancelling ends it within 2 seconds and leaves no folder behind. A break of the line says so and offers "Try again".
- *Test:* `home_windows_test.go`: progress, cancel, broken line, folder gone.

**S-13 · Gitbox has a window and an icon of its own**
P1, size M. Needs W-09, S-10. Solves UX-45.
- *Do:* [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) section 11. Edge shows the launch file in a window without tabs. If Edge is missing or refuses, the default browser opens as today. The icon appears in the window, the taskbar, the Start menu and Settings.
- *Files:* `internal/winsys/desktop_windows.go` (`OpenInBrowser`), `internal/cli/browser_windows.go`, an icon in `internal/web/assets/` and in the program (`cmd/gitbox/`), `server.go` (`contentType`), `assets_test.go` (one binary file), `install.ps1`
- *Done when:* Start menu, then a window called after the project with Gitbox's icon, on Windows 11 with Edge. The way back to the default browser was tried with Edge removed and with a policy that forbids it. No new program is installed.
- *Test:* `uiweb_test.go`: which program is started. In the Windows VM: normal, 200 % scaling, without Edge.

## 7. Phase 4: work together, and undo

Students work in teams, and mistakes are daily. Both must cost one press, not a rescue.

**Built on 25 December 2026.** The decisions are in D-088 (h) to (k). Undo and bringing back were used by hand on the Windows test PC with Visual Studio 2026 open, and every view was looked at in Chrome on Linux in both themes, from 360 to 1440 pixels. Different from what is written below, or still open:

- T-01: two people were tried against a stand-in for GitHub, not yet at the real one.
- T-02: after a clash there is one more press, "Finish combining", so that the result can be looked at first.
- T-04: Visual Studio reads the files again by itself. If one of them is open there with changes that are not saved, Gitbox stops before it writes anything and names it.
- T-05: the result shows at most 400 lines, the places where the two versions differed. A longer one is looked at in Visual Studio.
- T-06: getting the latest is one line with the number and the names; the checkpoints that came stand below it as lines of their own.
- T-08: an older checkpoint that is not on GitHub is also undone by a new one. Only the newest one can be taken back.

| Task | Outcome | Priority | Size | Needs | Solves |
|---|---|---|---|---|---|
| T-01 | She hears that Rohan shared something | P0 | M | W-02 | UX-15 |
| T-02 | Uploading never ends in a refusal | P0 | M | W-02, W-04 | UX-14 |
| T-03 | Getting the latest is one press | P0 | S | W-04 | UX-22 |
| T-04 | "Bring them back", right where the undo was | P0 | L | F-04, W-07 | UX-05 |
| T-05 | In a clash she sees names and the result | P0 | M | W-01, W-05 | UX-30, UX-31 |
| T-06 | History shows days, people and what can be done | P1 | M | W-01, W-05, T-07 | UX-27 |
| T-07 | A copy says what it is | P1 | S | – | UX-28, UX-05 |
| T-08 | A checkpoint or "Get latest" can be undone on the page | P1 | M | W-07 | UX-26 |

**T-01 · She hears that Rohan shared something**
P0, size M. Needs W-02. Solves UX-15.
- *Do:* Each backup already reads GitHub's list of branches (`managed/backup_windows.go`, `send`). Compare it with what is known; if the team's version moved, fetch quietly, count, and read the names. Also look when a project is opened and every five minutes while connected. Files are never touched.
- *Files:* `internal/managed/backup_windows.go`, `internal/cli/backup_windows.go`, `internal/web/api.go` (a new event), `internal/uiview/next.go`
- *Done when:* What a teammate shares appears within five minutes, with the name, without a press. Her own work from another PC is called hers. While not connected, no request leaves the PC and the fact says since when it is not known.
- *Test:* `internal/managed` tests against the stand-in for GitHub: another author, two authors, her own, nothing new, offline.

**T-02 · Uploading never ends in a refusal**
P0, size M. Needs W-02, W-04. Solves UX-14.
- *Do:* "Upload" looks at GitHub first (`PlanUpload` can do it with `fetch`). If a teammate was faster, the page leads through: bring the work in, choose where both changed the same lines, run the project once, upload. Nothing is ever forced.
- *Files:* `internal/web/api.go` (`plan`: upload), `combine.go`, `internal/app/sync.go`, `work.js`
- *Done when:* Nothing new: one press. New work without a clash: two presses and the advice to run it. With a clash: the choice in between. If somebody uploads in the last second, it starts again by itself and says so.
- *Test:* `api_test.go` against the stand-in: all four cases. `pagecheck.mjs`: the steps.

**T-03 · Getting the latest is one press**
P0, size S. Needs W-04. Solves UX-22.
- *Do:* No review: it only moves forward, never over changes, and a copy comes first (`GetLatestNow`). The result names people and pages. If she has checkpoints of her own, it takes the way of T-02.
- *Files:* `internal/web/api.go` (`plan`: get), `work.js`
- *Done when:* One press, and the result says who did what: "Got 2 checkpoints from Rohan: Contact page, Footer".
- *Test:* `api_test.go`: forward, nothing new, both sides new, changes in the way.

**T-04 · "Bring them back", right where the undo was**
P0, size L. Needs F-04, W-07. Solves UX-05.
- *Do:* A new operation writes chosen files from a copy back into the project (`recovery.Store.ReadBlob` reads them already). It takes a copy of the present state first. If a file was changed since, it asks which one to keep, file by file. The result of an undo knows its copy and offers this at once.
- *Files:* `internal/recovery/` (`store.go`, `restore.go`), `internal/app/undo.go`, `internal/web/api.go` (`recoveryRestore`), `work.js`
- *Done when:* Undo and bring back leave every file byte for byte as before, new and deleted ones included. Visual Studio shows the files again without a restart. A file in use is named, and nothing is half done.
- *Test:* Round trips over random folders. On Windows with a file held open. `api_test.go`: changed since, copy gone.

**T-05 · In a clash she sees names and the result**
P0, size M. Needs W-01, W-05. Solves UX-30, UX-31.
- *Do:* "Rohan's" instead of "GitHub's". Every finished file can be looked at and chosen again until the end. The checkpoint is called "Combine Rohan's work with mine" instead of Git's own sentence.
- *Files:* `internal/web/combine.go` (`conflict`, `settle`, `finishCombine`), `internal/app/combine.go`, `work.js`
- *Done when:* As in picture `p8`. After "Keep both" she sees the lines that result before she finishes. No text of Git's reaches the history.
- *Test:* `api_test.go` and `internal/app` tests: choose, look, choose again, finish. `pagecheck.mjs`.

**T-06 · History shows days, people and what can be done**
P1, size M. Needs W-01, W-05, T-07. Solves UX-27.
- *Do:* One list from checkpoints and actions, by day, in times and names. A line opens in place. "Undo" and "Bring them back" stand beside what they act on. Ids and Git's words are in Details.
- *Files:* `history.js`, `internal/web/api.go` (`activity`, `history`), `internal/app/record.go`
- *Done when:* As in picture `p7`. 500 lines stay quick. Nothing appears twice.
- *Test:* `api_test.go`: merging the two lists. `pagecheck.mjs` with 0, 1 and 500 lines.

**T-07 · A copy says what it is**
P1, size S. Needs nothing. Solves UX-28, UX-05.
- *Do:* Store with each copy which action made it and which files were chosen. Old copies keep a neutral name.
- *Files:* `internal/recovery/store.go` (`Manifest`), `capture.go`, `internal/app/app.go`, `internal/web/api.go` (`snapshotJSON`)
- *Done when:* "Before you undid changes to 2 files, 13:12". Copies made by older versions can still be read and restored.
- *Test:* `internal/recovery` tests: old and new form, unknown action.

**T-08 · A checkpoint or "Get latest" can be undone on the page**
P1, size M. Needs W-07. Solves UX-26.
- *Do:* While a checkpoint is not shared, "Undo" takes it back and leaves the files as they are. After "Get latest", "Undo" returns to before, if nothing else has happened. What is shared can only be undone by a new checkpoint, and the button says so.
- *Files:* `internal/app/undo.go` (`PlanReset`, `PlanRevert`), `internal/web/api.go`, `work.js`, `history.js`
- *Done when:* After undoing a checkpoint, message and files are back in the box as before the save. Nothing shared is ever rewritten.
- *Test:* `internal/app` tests: not shared, shared meanwhile by another PC, changes in between.

## 8. The pilot, and what comes later

### When the pilot can begin

- All P0 tasks are done, and their tests are green on Windows.
- The second rehearsal had no stop that needed a person to help.
- A signed release exists, or the lab PCs were prepared by staff.
- The checks of [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md), section 4, are ticked: app registered and allowed, accounts, phones, a way to report trouble.

### If the lectures come first

A smaller pilot is possible, with the PCs prepared more thoroughly. A shortcut for each team, `gitbox.exe` followed by the project's name (`wad-lab/CampusEvents`), opens that project without any question. This works today: the tests for these documents were started that way.

| Build | Leave out | Price |
|---|---|---|
| Phase 1, then W-01 to W-04, W-06, W-07, S-05, S-07 without Home, T-02 to T-04 | Home, download on the page, the dark theme, pages instead of files, history | The first steps are prepared by a person, so workflow 2 is not tested. The look is half new. A teammate's work is noticed only on request |

It gives early answers about saving, sharing and undoing. The three students of the real pilot should not be the ones in it, because a first use happens only once.

### Later

| Task | What | Why later | Size |
|---|---|---|---|
| **L-01** | Work areas on the page: start, switch, bring together, delete | `internal/app/branch.go` can do it. Nobody needs it in the first weeks, and it brings a new idea with it | M |
| **L-02** | Bring in a folder that already exists | The true answer to "her own project" (UX-25). Needs care: a folder may have a repository, secrets or a database in it | L |
| **L-03** | Undo any step from History | Grows out of T-04 and T-08, once we have seen which mistakes really happen | L |
| **L-04** | A start without a console | A second program without a window, or a console that is hidden. Touches signals, shutdown and the installer | M |
| **L-05** | Easy installation on a student's own laptop | Needs a published key, a Windows code signature or the Store, and a check for new versions. Today `-ForMe` works, but only through PowerShell. GitHub's limit of codes for one app has to be known by then | L |
| **L-06** | A command menu and more shortcuts | For people who know the words already. The experienced developer will ask for it | S |
| **L-07** | Other languages | All sentences are in Go already. First collect them in one place; then Hindi or others | L |
| **L-08** | Create a project on GitHub | Needs a new permission of the app. Worth it if L-02 is used | M |

Before any of them: does the pilot show that somebody was stopped without it?

## 9. Decisions only the owner can make

| | Question | Recommendation | Before |
|---|---|---|---|
| **Q1** | New brief, students first, both themes, sizes and corners: does [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md) become the spec? | Yes. It changes D-031's document, which is the owner's own | Phase 1 (F-13) |
| **Q2** | The words: *checkpoint* stays, *Upload* stays, *Sign in* becomes **Connect GitHub**, *End session* becomes **Finish and sign out** | Yes, and test the words with students first. *Share* was proposed for *Upload*; the owner decided on 24 Dec 2026 to keep *Upload*, which the class knows from Google Drive | Phase 1 (F-07) |
| **Q3** | May the page stay open as long as somebody uses the PC? Changes D-068 for Managed Mode | Yes. On a shared Windows account whoever sits there can open the folder anyway; the GitHub sign-in still ends after 15 minutes | Phase 1 (F-12) |
| **Q4** | The QR picture, and one way to GitHub's page from a student's own PC (P-ADR-12) | Yes. The address is fixed in the program | Phase 2 (W-06), S-11 |
| **Q5** | Hints, level and theme for each GitHub account, kept on the PC (D-024) | Yes. Only the account's number and three choices | Phase 2 (W-11) |
| **Q6** | A page before a project is chosen | Yes. S5 stays: nothing is opened unasked | Phase 3 (S-01) |
| **Q7** | May the page ask Gitbox to open Visual Studio and the folder? Narrows D-070 | Yes, as two fixed wishes without any text from the page | Phase 3 (S-05) |
| **Q8** | Sign in before a project is chosen | Yes, after a note of its own. For public projects GitHub then no longer limits the sign-in to one project | S-02 |
| **Q9** | A window of its own through Edge | Yes, with the default browser as the way back. Microsoft does not document the switch | S-13 |
| **Q10** | May Gitbox look at GitHub for news by itself while connected? | Yes. The backup does so already, every few minutes | Phase 4 (T-01) |
| **Q11** | What the combined checkpoint is called on GitHub | "Combine Rohan's work with mine" | Phase 4 (T-05) |
| **Q12** | The name. The Git project's rules cover new words that contain "Git" | Ask for permission or look for another name, before an icon and a public release are made. Not needed for the pilot. See [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md), section 11 | S-13, L-05 |

## 10. Which issue is solved where

All issues of [UX_AUDIT.md](UX_AUDIT.md). Some need more than one step.

| Issue | Tasks | Issue | Tasks | Issue | Tasks |
|---|---|---|---|---|---|
| UX-01 | F-01, W-03 | UX-16 | W-06, S-11 | UX-31 | T-05 |
| UX-02 | F-02 | UX-17 | F-12 | UX-32 | W-05 |
| UX-03 | F-03 | UX-18 | F-11, W-11 | UX-33 | W-09 |
| UX-04 | F-04 | UX-19 | W-05 | UX-34 | F-06 |
| UX-05 | F-07, T-04, T-07 | UX-20 | F-07 | UX-35 | W-10, S-12 |
| UX-06 | S-01, S-07 | UX-21 | F-05 | UX-36 | F-08, S-06 |
| UX-07 | S-01, S-02, S-03, S-04 | UX-22 | W-04, T-03 | UX-37 | S-08 |
| UX-08 | W-02, W-03 | UX-23 | F-12 | UX-38 | F-02, W-05 |
| UX-09 | F-10, W-08 | UX-24 | F-06 | UX-39 | W-09 |
| UX-10 | F-04 | UX-25 | S-09, L-02 | UX-40 | F-07 |
| UX-11 | W-02, W-03, S-05 | UX-26 | W-07, T-08 | UX-41 | F-12 |
| UX-12 | F-08 | UX-27 | T-06 | UX-42 | F-12 |
| UX-13 | F-08, W-04 | UX-28 | T-07 | UX-43 | W-09 |
| UX-14 | T-02 | UX-29 | F-07, L-01 | UX-44 | S-10 |
| UX-15 | T-01 | UX-30 | T-05 | UX-45 | F-13, W-12, W-13, S-13 |

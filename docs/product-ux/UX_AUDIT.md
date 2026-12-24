# UX audit

Every screen and workflow of Gitbox as a student on Windows meets it, the issue register, and a walk through each workflow as a first-time user with nobody to ask.

## 1. In short

A student who sits down alone today would most likely stop in the first minute, at a black window that asks for `OWNER/REPO`. Past that point the page is honest and careful, but it speaks Git, hides its main button, and does not say what to do next.

| | Critical | High | Medium | Low |
|---|--:|--:|--:|--:|
| Issues found | 9 | 17 | 14 | 5 |

- **Fix first:** twelve plain defects (section 2). Most are small and local, and five of them can make a student believe that work is lost or safe when it is not.
- **Then change the idea of the page:** from "a workbench for Git operations" to one place that answers *where is my work, and what do I do next?*
- **Then move the start into the browser,** so that no student meets a console.

How it was tested: see [REPOSITORY_AUDIT.md](REPOSITORY_AUDIT.md), section 2. Each finding is marked **seen** (reproduced in the running program), **code** (read, not run) or **reasoned** (a judgement).

## 2. Defects found by running it

These are faults against Gitbox's own intentions, not matters of taste.

| # | Defect | Evidence | Issue |
|--:|---|---|---|
| 1 | "Save checkpoint" is off the screen | 1280×800, eight changed files: the button is 1,464 px down a page of 1,589 px | UX-01 |
| 2 | A save in Visual Studio takes the keyboard out of the message box | The next letters typed are lost | UX-02 |
| 3 | The page does not notice that Gitbox has stopped | No change in 16 seconds with the port closed; the last status stays | UX-03 |
| 4 | After a refused save the page says "There are no changed lines to show here" | Nine files were changed. The refused save leaves them staged, and the page compares with the staging area | UX-04 |
| 5 | After "Undo changes" the page points to a "recovery strip" that is not there | The strip appears only after an interrupted session | UX-05 |
| 6 | New files are never shown | Eight files chosen, five listed; opening a new one shows a sentence, not the file | UX-10 |
| 7 | The message is thrown away when a save is refused | Typed text gone after "Back to changes" | UX-13 |
| 8 | A refused upload sends the student to a step that is refused too | "Get the latest first" → "Combine the two first" | UX-14 |
| 9 | Everything is 12.5 % smaller than the design says | The base size is set in `rem` on the root, so 1 rem is 14 px. Buttons have 11.4 px text, notes 10.5 px | UX-21 |
| 10 | Keyboard focus cannot be seen in high contrast | 14 of 16 stops show nothing | UX-24 |
| 11 | The edge of the message box is too faint | 1.88 to 1; 3 to 1 is required | UX-34 |
| 12 | The main button of the first page is below the edge in Edge at 1280×800 | "Continue to the workbench" needs scrolling | UX-18 |

The page's tests could not catch most of these: they run the script in a stand-in document that has no layout, focus ring or window size.

One question of this audit was answered while it was written. When a student ends Gitbox on one PC, GitHub ends her connection on every other PC as well. Since 24 December the engine notices this and says why (D-084 f); before, backups there failed without a clear reason. The plan uses it in the state "You are no longer connected".

## 3. Screen by screen

● good · ◐ weak · ○ poor · – does not apply

| Screen | Hierarchy | Clear words | Finding the way | Load on the mind | Feedback | Preventing errors | States | Access |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| Start (console) | ○ | ○ | ○ | ◐ | ◐ | ◐ | ◐ | ○ |
| First download (console) | ○ | ○ | ○ | ○ | ◐ | ◐ | ◐ | ○ |
| First page | ◐ | ○ | ◐ | ○ | ● | ● | ● | ◐ |
| GitHub code | ◐ | ◐ | ◐ | ◐ | ● | ● | ◐ | ◐ |
| Work, nothing changed | ○ | ◐ | ○ | ● | ◐ | – | ○ | ◐ |
| Work, files changed | ○ | ○ | ○ | ○ | ◐ | ◐ | ◐ | ◐ |
| Save review | ◐ | ◐ | ◐ | ○ | ● | ● | ● | ● |
| Results | ◐ | ◐ | ○ | ● | ● | – | ● | ● |
| Upload, get latest | ◐ | ◐ | ◐ | ○ | ● | ● | ● | ● |
| Combine | ● | ◐ | ● | ◐ | ● | ● | ◐ | ● |
| Undo changes | ● | ◐ | ● | ● | ○ | ● | ● | ● |
| Activity | ○ | ○ | ◐ | ○ | – | – | ◐ | ◐ |
| Copy (recovery snapshot) | ○ | ○ | ○ | ○ | ◐ | ● | ● | ◐ |
| Inspector | ◐ | ○ | ◐ | ◐ | – | – | ◐ | ● |
| Ending | ◐ | ◐ | ● | ◐ | ◐ | ○ | ● | ● |
| Removing the project | ● | ● | ◐ | ● | ● | ● | ● | ● |
| Code page after a pause | ◐ | ○ | ○ | ◐ | ● | ● | ● | ◐ |

### 3.1 The start

![The console asks for a number or OWNER/REPO, and refuses the name of a project it has just listed](img/01-start-console.png)

*Start menu → Gitbox. One unrelated entry is blanked out. The student typed the name shown on the screen.*

![The first download: a folder question, the notice about backups and a GitHub code, in the console](img/02-first-download.png)

*The first download. All of it is typed and read in the console.*

### 3.2 The first page

![The GitHub code and the question about experience, with the main button out of view](img/03-first-page.png)

Two decisions at once. A code is counting down, and below it stands a question that a beginner cannot answer ("adds amend, rearrange, reset and replacing GitHub's copy"). The button that goes on is below the edge.

### 3.3 Work, with nothing changed

![A nearly empty page: main, up to date as last fetched, no changes since the last checkpoint](img/06-nothing-to-do.png)

This is what a student sees after the first download. It says twice that nothing has changed. It does not say that the project is now on this PC, where, or that the next step is Visual Studio.

### 3.4 Work, with changed files

![Eight changed files and raw diff text; no save button anywhere](img/07-no-save-in-view.png)

The most important action in the product is not on the screen. The largest area holds `diff --git a/… b/…`, `index 417878f..87f4749 100644` and `@@ -70,6 +70,7 @@`.

![The same view in the lab, coming back with a project that has unfinished work](img/04-back-in-the-lab.png)

*Back in the lab the next day: half of the screen is the code, then a branch name, two warnings and diff text.*

### 3.5 Saving

![Save review with two message boxes and two blue Save checkpoint buttons](img/08-save-review.png)

![The save is refused: Git does not know your name and email](img/09-save-refused.png)

The refusal explains itself well, but its only button is "Back to changes". After that the message is gone, and the next picture is what the student finds.

![Nine files chosen, and "There are no changed lines to show here"](img/10-changes-gone.png)

### 3.6 Undoing and getting back

![Undo is done; a sentence promises a recovery strip that is not on the page](img/11-undone.png)

![Five copies with the same description, and a technical listing of one of them](img/12-recovery-copy.png)

### 3.7 Activity

![Activity with LOCAL · REVERSIBLE, commit ids, and advice to use revert or reset](img/13-activity.png)

### 3.8 Combining

![Both versions of a file with Yours and GitHub beside the lines, and four choices](img/14-combine.png)

The best screen of the product. It shows whose line is whose, nothing is final until the student finishes, and there is a way back.

### 3.9 Ending

![Before ending: a list of files and a calm sentence](img/15-before-ending.png)

![After ending: NOT on GitHub, in red](img/16-after-ending.png)

The strong words come when nothing can be done any more.

## 4. Issue register

"Student" means a first-time student without help. Task numbers refer to [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md).

### 4.1 Critical

**UX-01 · Save is off the screen** · Work · seen
- *What:* the page grows with the changed lines, and the message box and buttons sit at its end. 1.8 screens down at 1280×800, 1.6 at 1440×900, with only eight files.
- *Why:* the panes are meant to scroll, but the body has only a minimum height (`internal/web/assets/app.css:5`).
- *Student:* sees no way to save, concludes that Gitbox saves by itself, and leaves.
- *Do:* fix the height now (F-01); then move saving into the status block at the top of the page (W-03).

**UX-02 · Typing a message is interrupted** · Work · seen
- *What:* when Visual Studio saves, the message box is rebuilt and loses the keyboard. What is typed next disappears.
- *Why:* every event replaces that part of the page (`app.js:739`, called from `app.js:1443`).
- *Student:* writes a broken message, or believes the keyboard is faulty. With a screen reader or keyboard only, the place on the page is lost.
- *Do:* update in place; never rebuild a field that has the keyboard (F-02).

**UX-03 · A stopped Gitbox looks alive** · everywhere · seen
- *What:* after the console window is closed, or Gitbox crashes, the page keeps showing the last status, "backed up" included. The message "Lost contact with Gitbox" exists, but appears only when Gitbox answers with an error (`app.js:1453`).
- *Why:* the browser keeps trying to reconnect and never reports the connection as closed.
- *Student:* closes the black window because it looks like a leftover, works on for an hour, and nothing is backed up.
- *Do:* a clear, calm full-width notice within ten seconds, with what is safe and how to open Gitbox again (F-03).

**UX-04 · After a refused save the changes seem gone** · Work · seen
- *What:* "There are no changed lines to show here", with nine changed files.
- *Why:* the save adds the files to Git's staging area before it is refused, and nothing takes them out; the page compares with the staging area instead of the last checkpoint (`internal/gitop/inside.go:533`). The end page then says "modified, staged".
- *Student:* believes that the work is lost.
- *Do:* always compare with the last checkpoint, and leave nothing behind after a refusal (F-04).

**UX-05 · Undone work cannot be brought back without help** · Undo, Activity · seen
- *What:* the page promises that "the recovery strip can bring them back"; there is no strip. The real way: Activity → one of several copies that all say "taken before a Git operation" → a listing with `consistency best-effort` and `0666` → "Restore into a new folder" → copy files by hand from `CampusEvents-20261224T092751Z-e099bcfc`. The review speaks of `gitbox recover`.
- *Why:* the engine can write a copy only into a new folder, and the words were written for the command line.
- *Student:* one wrong click costs the work of an afternoon, although Gitbox has it.
- *Do:* a "Bring them back" button right where the undo ended, and in History (T-04, T-07). Until then, honest words with the exact steps (F-07).

**UX-06 · The app starts as a console window** · Start · seen
- *What:* the Start menu opens a black window with a typed question. It stays open for the whole session, prints codes and file paths, and closing it ends everything.
- *Why:* the page serves one project, so choosing one happens before it.
- *Student:* thinks something is broken, or closes it later (UX-03). "Limited familiarity with computers" and a console do not go together.
- *Do:* a Home page in the browser (S-01); the console starts minimised with one friendly sentence (S-07).

**UX-07 · The first project must be typed as `OWNER/REPO`** · First download · seen
- *What:* "For a project that is not here, type OWNER/REPO or its address on GitHub." Then a folder path with a default in square brackets. Typing the name shown on screen, `CampusEvents`, is refused with "That is neither a number from the list nor OWNER/REPO".
- *Student:* does not know the owner's name, the word "repo", or that a slash matters. Asks somebody.
- *Do:* connect GitHub first, then choose from the projects GitHub lists; or paste an address, with one line on where to find it (S-02, S-03, S-04).

**UX-08 · No plain answer to "is my work safe?"** · everywhere · seen
- *What:* five different words for kept work: saved in Visual Studio, checkpoint, uploaded, backup, recovery snapshot. Their states are spread over the branch line, two notes, a strip, Activity and the console.
- *Student:* cannot tell "safe" from "shared". Thinks a checkpoint reaches the team, or that a backup does.
- *Do:* one block with four facts: Saved, Backed up, Shared with the team, New from the team (W-02, W-03).

**UX-09 · The warning comes after ending** · Ending · seen
- *What:* before ending: "They stay in the project's folder on this computer". After: "NOT on GitHub: 9 files with changes in no checkpoint. It is only on this PC", and "Gitbox has stopped. You can close this tab."
- *Why it is serious:* on a shared PC, "only on this PC" can mean gone tomorrow.
- *Student:* reads the red words with no button to press.
- *Do:* say it before, with "Connect GitHub and back up" as the main button (F-10, W-08).

### 4.2 High

**UX-10 · New files are not shown** · Work · seen
- *What:* "All changes since the last checkpoint" leaves out files that are new. Opening one says only "This file is new and Git does not track it yet".
- *Student:* has just made a page, and it is the one thing missing.
- *Do:* show new files with their content (F-04).

**UX-11 · Nothing says what to do next** · Work, results · seen
- *What:* with nothing changed the page is empty. After the first download there is no way to Visual Studio, and the folder is named once, on the first page.
- *Student:* waits, clicks "Get latest", then asks.
- *Do:* one next step, always (W-02); "Open in Visual Studio" and "Show the folder" (S-05).

**UX-12 · "Sign in" is the answer, but there is no button** · Save, removal, download · seen
- *What:* three refusals end in "Sign in" and offer "Back to changes", "Check again" or nothing.
- *Student:* has to connect the words with a small button elsewhere on the page.
- *Do:* a refusal carries the action that solves it (F-08).

**UX-13 · The first save fails at the last step** · Save · seen
- *What:* without one earlier sign-in, the save is refused after the review: "Git does not know your name and email, which every checkpoint records." The typed message is lost.
- *Student:* did everything right and is told no.
- *Do:* say it before saving, keep the message, and save by itself once GitHub is connected (F-08, W-04).

**UX-14 · Sharing is refused twice in a team** · Upload · code
- *What:* the upload looks at GitHub "as last fetched" (`internal/web/api.go:1217`). If a teammate shared something, it is refused: "Get the latest first, then upload." Getting the latest is then refused too, because the student has checkpoints of their own: "Combine the two first".
- *Student:* meets two refusals in the most ordinary team situation and calls for help.
- *Do:* look first, then lead through it: bring Rohan's work in, run the project once, share (T-02).

**UX-15 · Nobody hears that the team has new work** · Work · seen, code
- *What:* the status is "as last fetched". Nothing looks by itself.
- *Student:* works for two hours on an old page and meets a clash.
- *Do:* look quietly while signed in, and say whose work arrived (T-01).

**UX-16 · The GitHub code panel is heavy and has gaps** · Connect · seen
- *What:* 340 of 800 px on every view, at every start on a shared PC. The address must be typed on the phone. When the code expires: "If the operation does not show a new one, start it again."
- *Student:* mistypes the address, or lets it expire while looking for the phone.
- *Do:* three numbered steps, a QR picture for the address, "Get a new code", a small form for returning students (W-06).

**UX-17 · Codes that look alike** · Start, page · seen

![Two codes for the page in the console, in the same form as GitHub's code behind it](img/05-codes-alike.png)

- *What:* GitHub's code and the page's own codes have the form `XXXX-XXXX`, and both are called sign-in codes.
- *Student:* types the wrong one on the phone, where it fails without a reason.
- *Do:* show the page's code only when the browser did not open, call it "page code" and give it another form (F-12).

**UX-18 · A question nobody can answer yet** · First page · seen
- *What:* "How much should Gitbox show?" with "amend", "rearrange" and "reset" in the answers, while the GitHub code runs out. The button to go on is below the edge. The answer is kept in the PC's configuration (`internal/config/experience.go:179`), so on a shared Windows account one student's choice greets the next.
- *Do:* start as Beginner without asking; the choice moves to Details (F-11) and belongs to the GitHub account (W-11).

**UX-19 · Raw diff as the main content** · Work · seen
- *What:* `diff --git`, `index`, `---`, `+++`, `@@` in the largest area, for beginners too.
- *Student:* takes it for an error, or learns to ignore the page.
- *Do:* first a list in words ("Register page: new", "Site.css: 2 places"), then the lines on request, without the machine parts (W-05).

**UX-20 · Git's words in a beginner's page** · everywhere · seen
- *What:* `main` as the headline, "branch", "as last fetched", "new, not tracked", "staged", `origin/main`, "↑1 ↓0", commit ids, "Merge remote-tracking branch 'origin/main' into main", "undo its changes with revert, or, before uploading, go back with reset", "`gitbox recover`", "`gitbox ui`".
- *Do:* the word list in [PRODUCT_UX_STRATEGY.md](PRODUCT_UX_STRATEGY.md) section 5, enforced by the page's test (F-07).

**UX-21 · Everything is too small** · everywhere · seen
- *What:* labels and buttons at 11.4 px, notes and folder names at 10.5 px, buttons 25 px high.
- *Student:* leans forward to read the very sentences that would help.
- *Do:* a real 16 px base, nothing under 13 px, controls of 36 px (F-05).

**UX-22 · Harmless steps ask for permission** · Save, Get latest · seen
- *What:* saving takes two screens with two message boxes, two blue "Save checkpoint" buttons and the same sentence twice. "Get latest" explains itself three times before it may look.
- *Why:* every action goes through the same review. Asking too often teaches people to click without reading.
- *Do:* reviews only where something is lost, shown to others, or undecided (W-04, T-03).

**UX-23 · A pause ends the page** · after 30 minutes · seen
- *What:* half an hour without a click or a saved file, and the page asks for "the code from the terminal". A lecture is longer than that.
- *Student:* does not know what a terminal is.
- *Do:* the page stays open while somebody uses the PC, by the same rule as the sign-out; otherwise one click opens it again (F-12).

**UX-24 · Focus is invisible in high contrast** · everywhere · seen (emulated)
- *What:* focus is drawn as a shadow, which high contrast removes, and the outline is switched off (`app.css:42`). 14 of 16 stops show nothing.
- *Do:* a real outline (F-06).

**UX-25 · No way in for an existing project** · Start · seen
- *What:* a student who began in Visual Studio has a folder, not a repository on GitHub. Gitbox has no path for that and does not say so.
- *Do:* now: words that lead through the possible way, an empty project on GitHub and copying the files in (S-09). Later: bring in a folder (L-02).

**UX-44 · Closing the tab loses the way back** · everywhere · code
- *What:* Gitbox runs on when its tab is closed. Opened again from the Start menu, it lists the project as "It is open in a Gitbox window"; choosing it is refused, because "the project is open in another Gitbox window on this PC" (`internal/managed/runner_windows.go:27`). The way back is the address and a code in the first black window.
- *Student:* closes tabs all day. Now has two black windows and no page.
- *Do:* opening Gitbox again shows the running page (S-10).

### 4.3 Medium

| ID | Screen | What and why | Student | Do | Seen |
|---|---|---|---|---|---|
| UX-26 | Results | After a save, undo or combine: a sentence and "Back to changes", although there are none. The next step is named but has no button | Stops | Results carry the next step (W-07) | seen |
| UX-27 | Activity | Capitals (`LOCAL · REVERSIBLE`), ids, seconds, month before day, two lists that overlap. Checkpoints cannot be opened | Does not come back | One history in days and names (T-06) | seen |
| UX-28 | Copies | All are called "taken before a Git operation"; nothing says what is in them | Guesses | "Before you undid changes to 2 files" (T-07) | seen |
| UX-29 | Work areas | Shown with `origin/` and arrows, then "Starting, switching and deleting work areas is in the terminal interface" | Sees a door without a handle | Hide until they work on the page (F-07, L-01) | seen |
| UX-30 | Combine | "GitHub" instead of the person; no look at the result ("Keep both" left two `font-size` lines); a settled file cannot be chosen again | Unsure what was kept | Names, a look at the result, choose again (T-05) | seen |
| UX-31 | Combine, Upload | The combined checkpoint is called "Merge remote-tracking branch…" for everybody on GitHub | Thinks something odd was uploaded | "Combine Rohan's work with mine" (T-05) | seen |
| UX-32 | Save | Files can be left out one by one. A page without its `.designer.cs` or project file does not build for the others | Breaks the team's project without knowing | Files of one page belong together; say so when one is left out (W-05) | reasoned |
| UX-33 | Header | "Managed Mode · your own folder", "Inspector" and "Experience" stand beside the student's work all the time | Noise, and worry about "managed" | Move to Details (W-09) | seen |
| UX-34 | Forms | Field edges 1.88 to 1; check boxes 13 px | Misses the field, misses the box | Visible edges, larger rows to click (F-06) | seen |
| UX-35 | Waiting | "Reading the workspace." on an empty page; the console's list came after up to 14 seconds with three projects on a busy PC | Clicks again | Skeletons, progress, "still working" (W-10) | seen |
| UX-36 | Errors | "The terminal where it runs says why", "Your teacher or the repository's owner can tell you" | Has to ask | Each refusal ends in something the student can do (F-08, S-06) | seen, code |
| UX-37 | Visual Studio | Its own "Git" menu, "Git Changes", "Add to Source Control" and "Select Repository" are always in view; "Create Git Repository" stops Gitbox | Uses the wrong one | A one-time note, and a repair that needs no Explorer (S-08) | seen, code |
| UX-38 | Keyboard | Two stops for every file before the message box; no way to skip; focus stays on the menu when the view changes | Many key presses | One stop per list, arrows inside, focus to the new heading (F-02, W-05) | seen |
| UX-45 | everywhere | It looks like an instrument for experts: dense, small, names in a typewriter face, three grey bars of equal weight, light only. It is one browser tab among others, with a globe as its sign in the taskbar | Takes it for a website or for something made for others, and loses the tab | The new direction, both themes (F-13, W-12, W-13), a window and an icon of its own (S-13) | seen |

### 4.4 Low

| ID | Screen | What | Do |
|---|---|---|---|
| UX-39 | everywhere | The browser tab always says "Gitbox" | "CampusEvents: 8 files to save – Gitbox" (W-09) |
| UX-40 | Strip | A warning colour for "Nothing has been lost" | A neutral note (F-07) |
| UX-41 | Help | `gitbox --help` on Windows begins "Gitbox for Windows is not finished." | Reword (F-12) |
| UX-42 | Console | Cancelling prints "gitbox: interrupt signal received" | "Cancelled. Nothing was changed." (F-12) |
| UX-43 | Phone width | The header takes four rows at 360 px | Solved by the new header (W-09) |

## 5. A first-time student, alone

A simulation by an experienced reviewer, not a test with people. It shows where to look first; [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md) checks it with real students.

**Asha** studies in her second year. She uses her phone for everything, has used Word, and has written three weeks of ASP.NET pages in Visual Studio. She made a GitHub account last week because the teacher said so. She has never used Git or a terminal, reads English slowly, and nobody is free to help.

**H** hesitates · **C** confused · **W** wrong idea · **X** gives up or asks

### 5.1 Summary

| # | Workflow | Alone today? | Where it breaks | After phases 1 to 4 |
|--:|---|---|---|---|
| 1 | Install on her own laptop | No | A pasted PowerShell command, no signed release yet, and a warning from Windows | Later (L-05); lab PCs are prepared by staff |
| 2 | Open Gitbox and get the project | No | `OWNER/REPO` in a console | Yes |
| 3 | Connect GitHub | With luck | Address typed by hand, look-alike codes | Yes |
| 4 | Find out what to do first | No | An empty page | Yes |
| 5 | Work in Visual Studio and come back | Partly | The black window, a closed tab, the 30 minutes | Yes |
| 6 | Save progress | Unlikely | The button is off the screen; the first save is refused | Yes |
| 7 | Share with the team | Unlikely | Two refusals when a teammate was faster | Yes |
| 8 | Get a teammate's work | Partly | Nothing says that there is any | Yes |
| 9 | Settle a clash | Partly | Good screen, no look at the result | Yes, with some thought |
| 10 | Undo a mistake | Yes | | Yes |
| 11 | Get undone work back | No | The strip that is not there | Yes |
| 12 | Know whether work is safe | No | Five words, no answer | Yes |
| 13 | Leave a lab PC | Partly | The warning comes too late | Yes |
| 14 | Go on at another PC | Partly | Offered well, but again after the console | Yes |
| 15 | Recover from trouble (no internet, Gitbox closed) | No | The page looks alive | Yes |
| 16 | Start with her own Visual Studio project | No | Not supported, and not said | Guided now, solved later |

Today she can do **one** of sixteen alone, and six more only in part or with luck. The aim for the pilot is fourteen.

### 5.2 Workflow by workflow

**2 · Open Gitbox and get the project**

| Step | What she sees | What she thinks and does | |
|---|---|---|:-:|
| Clicks Gitbox in the Start menu | A black window; after some seconds "No projects on this PC yet. Type OWNER/REPO, or the project's address on GitHub, to download it." | "Is this a virus? What is a repo?" | C |
| Types `CampusEvents` | "That is neither a number from the list nor OWNER/REPO, such as octo/StudentWeb." | Types `octo/StudentWeb`, because it is the only example | W |
| Tries the address | Works, if she finds it | Has the project open only on her phone; types 40 letters | H |
| "Folder, or Enter for this one [C:\Users\…]:" | A path in brackets | Types "yes" | W |
| Reads five lines about backups, then a code | | Skips the text | H |

*Improve:* Home page → "Connect GitHub" → choose from a list → the folder is chosen by itself → "Open in Visual Studio". Nothing is typed. (S-01 to S-05)

**3 · Connect GitHub**

| Step | What she sees | What she thinks and does | |
|---|---|---|:-:|
| "Sign in to GitHub on your phone, not on this computer" | Good heading | Takes out her phone | |
| `https://github.com/login/device` | Must be typed | Searches Google for "github login device"; may land on an advert or a fake page | W |
| The code | Large and clear | Types it. Her phone wants a password and a second factor | H |
| "Authorize" on the phone | GitHub's words | Is this allowed? Presses it | H |
| Looks up | The page goes on by itself | Relief | |
| It took too long | "This code has expired. If the operation does not show a new one, start it again." | Start what again? | X |

*Improve:* a QR picture, which also keeps her from fake pages; three numbered steps that say what the phone will ask; "Get a new code"; "Connected as Asha". (W-06)

**4 · Find out what to do first**

She sees `main`, "up to date, as last fetched" and "No changes since the last checkpoint". She reads "no changes" as "nothing here", presses "Get latest", reads three explanations, presses again, and is where she was. **X**

*Improve:* "CampusEvents is on this PC. Open it in Visual Studio and start working. Gitbox notices when you save." with that button. (W-02, S-05)

**5 · Work in Visual Studio and come back**

| Step | What happens | | 
|---|---|:-:|
| Opens Visual Studio, looks for the project | Must find `source\repos\CampusEvents` and the `.sln` file herself | H |
| Sees "Add to Source Control" and "Create Git Repository" in Visual Studio | "The teacher said Git, so I need this." Gitbox then stops saving and backing up, and says why | W |
| Closes the black window | Gitbox ends; the page shows nothing | W |
| Or closes the tab, with ten others | Opening Gitbox again is refused: "open in another Gitbox window" | X |
| Comes back after the lecture | "Type the code from the terminal" | X |

*Improve:* S-05, S-07, S-08, S-10, F-03 and F-12.

**6 · Save progress**

| Step | What she sees | What she thinks and does | |
|---|---|---|:-:|
| Comes back with eight changed files | Code, minus signs in red | "Red means wrong." | W |
| Looks for "Save" | It is not there | Presses Ctrl+S; the browser offers to save a web page | X |
| Finds it by scrolling | "Optional here; the review suggests one" | Leaves it empty | H |
| Reads the review | "3 new files Git does not track yet will be added" | Presses the first blue button, on the left; the review opens again | C |
| Presses the right one | "Git does not know your name and email" | She typed no name anywhere | X |

*Improve:* message and button in view, one step, "Connect GitHub first" before the attempt, and the message kept. (F-01, W-03, W-04, F-08)

**7 · Share with the team**

"Upload 2 checkpoints" is a clear button. The review shows commit ids and, after a combination, "Merge remote-tracking branch…". If Rohan was faster, she reads "Get the latest first, then upload", does so, and reads "Combine the two first; Gitbox does not combine work without asking". She has now done what she was told and been refused twice. **X**

*Improve:* "Rohan shared 2 checkpoints while you worked. Bring them in", then "Run your project once, then share". (T-01, T-02)

**8 · Get a teammate's work.** "Get latest" is well named. Nothing tells her when to press it, and the result names no person and no page. **H** *Improve:* T-01, T-03.

**9 · Settle a clash.** She understands "Yours" and "GitHub", but looks for "Rohan". "Keep both" sounds fair, so she presses it, and does not see that the header now has two sizes. **W** *Improve:* the teammate's name, the result before finishing, "Choose again". (T-05)

**10 and 11 · Undo, and getting it back.** The undo itself is clear, and its red button and its list are right. She notices that she needed one of the files. "The recovery strip can bring them back": there is none. **X** *Improve:* "Bring them back" on the spot, and for 30 days in History. (T-04)

**12 · Is my work safe?** She sees "2 checkpoints not uploaded" and "Everything you had at 13:23 is on GitHub", and cannot say whether the work of the last hour is safe, or whether Rohan has it. **C** *Improve:* the four facts. (W-02)

**13 · Leave a lab PC.** "End session" is not how she would say it; she would close the lid. If she presses it: a list of files marked "modified, staged", "They stay in the project's folder on this computer", which sounds good, and a blue button. Then red words on a dead page. **W** *Improve:* "Finish and sign out", with the truth and the way to safety first. (F-10, W-08)

**14 · Go on at another PC.** Gitbox offers the backup by itself: "Bring it back". One of the best moments of the product, but she reaches it only through the console. *Improve:* S-01.

**15 · Trouble.** Without internet: "Gitbox cannot reach GitHub. Nothing was uploaded, and your files are as they were. Check the internet connection, then try again." Good. With Gitbox closed: nothing at all, then "the terminal where it runs says why". **X** *Improve:* F-03.

**16 · Her own project.** She has a folder with three weeks of work. Nothing in Gitbox mentions this case. **X** *Improve:* S-09, then L-02.

### 5.3 What the walk teaches

1. **Most stops come before any Git idea.** Console, typed names, codes, missing buttons, small text.
2. **The page explains operations; she asks about her work.** "What does Upload do?" is answered well. "Is it safe?" and "what now?" are not.
3. **Dead ends hurt more than hard words.** She can live with an unknown word if there is a button for the next step.
4. **The good parts share a form:** who, what, is it safe, and a way back. Extend that form everywhere.

## 6. What works and should be copied elsewhere

| Pattern | Where today | Use it also for |
|---|---|---|
| What happened · is it safe · what next | Refusals | Every result and every status |
| Whose line is whose, in words and not only in colour | Combine | Changed lines, history |
| A button that does the thing named in the note | "Save in Visual Studio" | Connect, bring back, share |
| Saying who can see it | Backup notice | Sharing |
| Going on by itself | After the phone's approval | Saving after connecting |

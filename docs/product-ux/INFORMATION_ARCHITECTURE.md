# Information architecture

Which places Gitbox has, what stands where, what the next step is in every state, and how a student gets from the Start menu to shared work.

◇ marks everything that needs something new from the engine. Without the mark, the engine has it today.

## 1. In short

- **Four places:** Home, Work, History, Details. A student needs the first two on most days.
- **One workspace answers everything.** The central question was whether Gitbox can show, in one understandable place, what project it is, whether the work is saved, whether updates are waiting, whether the work is shared, and whether something needs attention. **Yes.** Every one of these facts is known today; it is spread over five places. Section 3 brings it together.
- **One next step.** Gitbox works it out from the real state, in one function in Go, so that all interfaces say the same.
- **No Git object is a place.** There is no "Branches" or "Commits" page. There are people, pages, days and one project.

## 2. The map

```mermaid
flowchart TB
  START(["Start menu: Gitbox"]) --> HOME["Home ◇<br/>projects on this PC,<br/>get a project"]
  HOME -->|"Connect GitHub"| CON["Connect<br/>phone and code"]
  CON --> HOME
  HOME -->|"Open"| WORK["Work<br/>status, next step,<br/>what changed"]
  WORK <--> HIST["History<br/>checkpoints, people, days,<br/>copies"]
  WORK <--> DET["Details<br/>folder, account, words of Git,<br/>help for support"]
  WORK -->|"both changed the same lines"| COM["Combine<br/>choose what to keep"]
  COM --> WORK
  WORK -->|"Finish and sign out"| FIN["Finish<br/>what is safe, what is not"]
  FIN --> END(["Closed"])
```

| Today | Becomes | Why |
|---|---|---|
| Console: list, `OWNER/REPO`, folder question | **Home** ◇ | A student should never have to type into a console |
| First page: code and experience question | Gone. The code belongs to **Connect**, the choice to **Details** | It decides nothing a beginner can decide |
| Workbench | **Work** | |
| Sign-in band on every view | **Connect**, as a step on Work and Home; a single line when it is put off | It took 340 of 800 pixels on each view |
| Recovery strip, backup note, editor note, branch line | The **four facts** in the status block | Five places became one |
| Activity: work areas, snapshots, checkpoints, two lists | **History**, one list by day | |
| Inspector | **Details** | |
| End session | **Finish and sign out** | |

**One window, one project.** The program serves one project at a time, and that stays. Another project is opened by opening Gitbox again. The project's name in the header is therefore a title, not a switch.

## 3. One workspace

### The six questions

| A student asks | Where it is answered | From | Today |
|---|---|---|---|
| Which project is this? | Header, window title | `state.repo` | Header |
| Is my work saved? | Fact 1, headline | Changed files, Visual Studio's unsaved files | Branch line, file list, note |
| Is it safe if this PC breaks? | Fact 2 | `BackupState` | Note at the left |
| Do the others have it? | Fact 3 | `ahead`, `fresh` | Branch line, in Git's words |
| Is there anything new from the others? | Fact 4 | `behind`; a quiet check ◇ | "As last fetched" |
| Does something need me? | Headline and main button | All of it, in the order below | Nowhere |

### Work: the task, and where the work is

At the left stands the task: what is, what to do, what changed. At the right stand four facts, the same four on every day. In a wide window they stay in view while a long list scrolls. Headline, action and facts together are called the **status block** in these documents.

```
+----------------------------------------------------------------------------------------+
|  CampusEvents   Work   History   Details        Help   asha-k   [ Finish and sign out ]|
+----------------------------------------------------------------------------------------+
|                                                                                        |
|  You changed 8 files since your last checkpoint         Where your work is             |
|  The last one was "Event list with dates",                                             |
|  today at 13:05.                                         o  Saved                      |
|                                                             8 files are in no          |
|  +--------------------------------------------------+       checkpoint yet             |
|  | What did you do?                                 |                                  |
|  | Registration page with a check of the email      |   v  Backed up                   |
|  |                                                  |      Today at 13:23,             |
|  | Ctrl+Enter              [[ Save checkpoint ]]    |      with everything             |
|  +--------------------------------------------------+                                  |
|                                                          o  Uploaded                   |
|  What changed                        Undo changes           2 checkpoints to upload    |
|  --------------------------------------------------         [ Upload ]                 |
|  > Register page   Register.aspx, .cs, …      New                                      |
|  > Events page     Events.aspx, .cs      2 places        v  From the team              |
|  > Master page     Site.Master            1 place           Nothing new at 13:20       |
|  > Styles          Site.css              2 places           [ Check for updates ]      |
|  > Project file    CampusEvents.csproj    1 place                                      |
+----------------------------------------------------------------------------------------+
```

`[[ … ]]` is the main button; there is never more than one. `[ … ]` is another button. Words without a frame, such as "Undo changes", are quiet buttons. `v` is a check mark, `o` a circle, `>` opens a row in place. The same view in the real fonts, light and dark:

![Proposed Work view, light](img/p1-work-light.png)

*Proposal, made before it was built. More pictures and all measures are in [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md). The other sketches below show the task only; the four facts stand beside it.*

### The next step in every state

The first row that is true wins. Everything else is still visible in the facts.

| # | State | Headline | Sentence | Main button | Also there |
|--:|---|---|---|---|---|
| 1 | The page gets no answer | **Gitbox is closed** | Your files are on this PC. What you changed after 13:23 is not backed up. To go on, open Gitbox from the Start menu. | – | Try again |
| 2 | A second repository in the folder | **Saving is paused** | Visual Studio made a repository of its own in this folder. Until it is gone, Gitbox cannot save or back up. Your files are not affected. | Repair the folder ◇ | What happened? |
| 3 | Combining, with open choices | **Choose what to keep in 2 places** | You and Rohan changed the same lines on the Events page. | Choose | Go back to before combining |
| 4 | Combining, all chosen | **Everything is chosen** | Look at the result, then finish. | Finish combining | Go back to before combining |
| 5 | A newer backup from another PC, or typing that was never saved | **You have newer work from another PC** | Backed up on 23 Dec at 16:40, with 3 files that were in no checkpoint. | Bring it back | Keep what is here |
| 6 | Not connected, and not put off | **Connect GitHub first** | Gitbox then backs up your work by itself, and you can share it. | Connect GitHub | Not now |
| | The same, but she was connected before | **You are no longer connected** | You were away for 15 minutes, so Gitbox signed you out. What you changed after 13:23 is not backed up. | Connect again | Not now |
| 7 | Changed files | **You changed 8 files since your last checkpoint** | The last one was "Event list with dates", today at 13:05. | Save checkpoint | Undo changes |
| 8 | Both sides have new work | **You and Rohan both have new work** | Gitbox puts it together. Where both changed the same lines, you choose. | Combine | See what is new |
| 9 | Only the team has new work | **Rohan shared 2 checkpoints** | Registration page. Check of the email address. | Get latest | See what is new |
| 10 | Checkpoints not uploaded | **2 checkpoints are not uploaded yet** | Your team and your teacher cannot see them on GitHub yet. | Upload 2 checkpoints | See what is in them |
| 11 | Just downloaded, nothing done yet | **CampusEvents is ready** | Open it in Visual Studio and start working. Gitbox notices when you save. | Open in Visual Studio ◇ | Show the folder ◇ |
| 12 | Nothing to do | **Everything is saved and shared** | Last checkpoint: "Event list with dates", today at 13:05. | Open in Visual Studio ◇ | Finish and sign out |

**Why this order.** 1 and 2 make every other statement unreliable. 3 and 4 are half-finished work. 5 needs a folder without changes, so it comes before new work. 6 makes all that follows safe. 7 comes before 8 to 10, because saved work can always be brought back, whatever happens next. 11 and 12 are rest.

**Saving without a connection.** Once connecting was put off, state 7 applies and saving works, if Gitbox knows her name from an earlier time. If not, the sentence says so, and the button becomes "Connect and save checkpoint": both steps in the right order, with one press.

**Why a connection ends.** Three reasons, and the sentence names the right one: nobody touched the PC for 15 minutes; Windows was locked; or she finished on another PC. The last one surprises people. GitHub ends all of a person's Gitbox connections together, on every computer (D-084 f, seen on 24 December). The engine now notices this and says so; the page only has to pass it on.

**Names.** "Rohan" is the author of the checkpoint. With two people: "Rohan and Meera shared 5 checkpoints". With more: "3 people shared 9 checkpoints". If the work is the student's own from another PC: "You shared 2 checkpoints from another PC". If nobody else has ever worked on the project: "2 new checkpoints are on GitHub".

### The four facts

| Fact | Quiet | Needs a look | Not known |
|---|---|---|---|
| **Saved** | Everything is in a checkpoint | Register.aspx.cs is not saved in Visual Studio · *Save it there* | |
| **Backed up** | Today at 13:23, with everything | Not since 12:50: GitHub cannot be reached. Gitbox keeps trying | Working on it |
| | | No. Your work is only on this PC · *Connect GitHub* | |
| **Uploaded** | Everything | 2 checkpoints to upload · *Upload* | |
| **From the team** | Nothing new at 13:20 | 2 checkpoints from Rohan · *Get latest* | Not checked since 12:50 · *Check for updates* |

Each fact has one of three signs: a check mark for done, a circle for still to do, a triangle for "needs a look". The words always say it too. "Changed files" and "to share" are ordinary states of a working day; they have the circle and stay quiet. What is not known has the circle as well, and says so. No line joins the four, because work can be backed up while nothing is saved.

## 4. The screens

### Home ◇, the first time

```
+----------------------------------------------------------------------------------------+
|  Gitbox                                                                       Help     |
+----------------------------------------------------------------------------------------+
|  Get your project in three steps                                                       |
|                                                                                        |
|  1  Connect GitHub             With your phone. No password on this PC.                |
|                                [[ Connect GitHub ]]                                    |
|  2  Choose your project                                                                |
|  3  Open it in Visual Studio                                                           |
|                                                                                        |
|  You started in Visual Studio and have no project on GitHub yet?  How to begin         |
+----------------------------------------------------------------------------------------+
```

### Home ◇, later

```
+----------------------------------------------------------------------------------------+
|  Gitbox                                                 Help   asha-k      Sign out    |
+----------------------------------------------------------------------------------------+
|  Projects on this PC                                                                   |
|                                                                                        |
|  CampusEvents                                                                          |
|  Last used today at 13:20 by asha-k. GitHub has all of it.             [[ Open ]]      |
|  ------------------------------------------------------------------------------------  |
|  StudentWeb                                                                            |
|  Last used yesterday by rohan-m. 2 checkpoints are only on this PC.     [ Open ]       |
|  ------------------------------------------------------------------------------------  |
|                                                                                        |
|  [ Get another project from GitHub ]            Paste an address                       |
+----------------------------------------------------------------------------------------+
```

Choosing from a list needs a change in how the sign-in works (S-02, S-03). Until it exists there is one field, "Address of the project on GitHub", with a line that says where to find it, and step 2 above reads "Paste your project's address" (S-04).

The sentences are those of `standing()` today. A project is never opened unasked (S5). If one is open already, in a tab that was closed, it stands first, with "Show it" as the main button. The main button stands beside the project that the connected person used last; with nobody connected no row has one.

### Connect GitHub

```
|  Connect GitHub with your phone                                                        |
|                                                                                        |
|  1  Scan the picture with your phone's camera                  +---------------+       |
|     Or open github.com/login/device on the phone.              |               |       |
|                                                                |  QR picture   |       |
|  2  Type this code there                                       |               |       |
|     WDJB-MJHT                                                  +---------------+       |
|     Works for 14 more minutes. Get a new code                                          |
|                                                                                        |
|  3  Press Authorize                                                                    |
|     This page goes on by itself.                                                       |
|                                                                                        |
|  While you are connected, Gitbox backs up your work to GitHub every few minutes.       |
|  Everybody who can open the project there can see the backup.                          |
|  Your password stays on your phone.                                                    |
|                                                                                        |
|  [ Not now ]    This is my own PC ◇                                                    |
```

Afterwards: "Connected as asha-k", and what was waiting goes on by itself. When a project's owner has not allowed Gitbox yet, the list is empty and says so, with a message for the owner to copy.

### Work, right after the download

```
|  CampusEvents is ready                                                                 |
|  Open it in Visual Studio and start working. Gitbox notices when you save.             |
|                                                                                        |
|  [[ Open in Visual Studio ]]    [ Show the folder ]                                    |
```

The facts read: Everything is in a checkpoint. Everything is on GitHub. Everything is shared. Nothing new at 10:02.

### Work, after a checkpoint

The result stands above the headline until the next change. Nothing slides in and disappears.

```
|  v  Saved "Registration page with a check of the email address"   Undo ◇               |
|                                                                                        |
|  3 checkpoints are not uploaded yet                                                    |
|  Your team and your teacher cannot see them on GitHub yet.                             |
|                                                                                        |
|  [[ Upload 3 checkpoints ]]     See what is in them                                    |
```

### Uploading, when a teammate was faster

Upload looks at GitHub first, so there is no refusal. It leads through three steps, each a next step of its own.

```mermaid
flowchart TB
  A["Upload 3 checkpoints"] --> L{"Gitbox looks:<br/>anything new?"}
  L -->|"no"| S["Uploaded.<br/>Rohan and Meera can get it"]
  L -->|"yes"| B["Rohan uploaded 2 checkpoints<br/>while you worked.<br/><b>Bring them in</b>"]
  B --> O{"same lines?"}
  O -->|"no"| R["Rohan's work is in.<br/>Run your project once, then<br/><b>Upload 4 checkpoints</b>"]
  O -->|"yes"| C["Choose what to keep"] --> R
  R --> S
```

The pause before sharing is deliberate. Combined code has not run yet, and what is shared reaches everybody.

### Combining

```
|  You and Rohan changed the same lines                                                  |
|  Nothing is final until you finish.                                                    |
|                                                                                        |
|  Events page, Events.aspx, line 14                                                     |
|                                                                                        |
|  Yours                                    Rohan's                                      |
|  <h1>Events in March</h1>                 <h1>Campus events</h1>                       |
|                                                                                        |
|  [ Keep mine ]   [ Keep Rohan's ]   [ Keep both ]   Edit in Visual Studio              |
|                                                                                        |
|  v  Styles: Site.css, both kept                  Look at the result     Choose again   |
|                                                                                        |
|  [[ Finish combining ]]  after 1 more choice           Go back to before combining     |
```

### Undo, and bringing back ◇

```
|  v  Undid your changes to 2 files                  Bring them back                     |
|     Events.aspx and Site.css are as they were at 13:05.                                |
```

Bringing back takes a copy first, writes the files into the project, and says so in the same place. If a file was changed since, the student is asked which one to keep.

### History

```
|  History                                              Everything    Only checkpoints   |
|                                                                                        |
|  Today                                                                                 |
|  > 13:31   You     Registration page with a check of the email address      [ Undo ] ◇ |
|  > 13:12   You     Undid changes to 2 files                     [ Bring them back ] ◇  |
|  > 11:52   Rohan   Contact page                                                        |
|  > 11:40   You     Got 2 checkpoints from Rohan                                        |
|                                                                                        |
|  Yesterday                                                                             |
|  > 16:40   You     Event list with dates                                               |
```

One line for each thing that happened, by day, with names. A line opens in place and shows which files it changed and whether it is shared. Copies belong to the action that made them and are not a list of their own.

### Finish and sign out

When everything is on GitHub there is no question. Gitbox makes a last backup, signs out, and says so. Otherwise:

```
|  Your work is only on this PC                                                          |
|  8 changed files and 2 checkpoints are not on GitHub. On a shared PC they can be       |
|  gone tomorrow.                                                                        |
|                                                                                        |
|  [[ Connect GitHub and back up ]]     [ Finish anyway ]          Go back               |
```

The last page says what is where: "Everything is on GitHub. You are signed out. You can close this window." Below it in small type: "If Gitbox is open on another PC of yours, connect again there." On a shared PC it offers "Remove CampusEvents from this PC", which works only when GitHub has all of it.

### Gitbox is closed

A band across the top, within ten seconds, on every view. The rest of the page turns pale and its buttons stop working, so that no old "Backed up" can be read as true.

```
|  Gitbox is closed                                                                      |
|  Your files are on this PC. What you changed after 13:23 is not backed up.             |
|  To go on, open Gitbox from the Start menu.                              Try again     |
```

### Details

For the curious, the teacher and whoever helps. Nothing here is needed for daily work.

| Section | Holds |
|---|---|
| This project | Folder, address on GitHub, size, "Remove from this PC" |
| GitHub | Who is connected, what Gitbox may do there, sign out |
| In Git's words | Branch, last checkpoint's id, what Gitbox ran last |
| Databases | Those in `App_Data`, and the copy for GitHub |
| How much to show | Beginner, advanced, expert |
| How it looks | Same as Windows, light, dark |
| For support | What happened in this session, "Copy a report" |

### Smaller windows

A student may dock Gitbox beside Visual Studio. Below 960 pixels everything stands in one column: headline, box, facts, what changed. Below 768 the header takes two rows and the account moves into Details; below 640 the main button takes the full width. The order never changes and nothing is hidden.

![Proposal at 360 pixels](img/p11-narrow.png)

## 5. Journeys

### The first time

| | Where | Asha | Gitbox |
|--:|---|---|---|
| 1 | Start menu | opens Gitbox | shows Home ◇ |
| 2 | Home | presses "Connect GitHub" | shows the picture and the code |
| 3 | Her phone | scans, types the code, presses Authorize | goes on by itself |
| 4 | Home | chooses CampusEvents ◇ | downloads it, with progress ◇ |
| 5 | Work | presses "Open in Visual Studio" ◇ | opens the right solution |
| 6 | Visual Studio | works, and saves with Ctrl+S | notices it, and backs up |
| 7 | Work | writes one sentence, presses "Save checkpoint" | keeps the project as it is now |
| 8 | Work | presses "Upload" | puts it into the team's project |
| 9 | Work | presses "Finish and sign out" | makes a last backup, signs her out |

Decisions a student makes: which project, what to call the checkpoint, when to share. Text typed on the PC: one sentence, the message.

### Every day

```mermaid
sequenceDiagram
  actor A as Asha
  participant V as Visual Studio
  participant G as Gitbox
  participant H as GitHub
  A->>G: opens CampusEvents
  G->>H: looks for new work, by itself
  G-->>A: Rohan shared 2 checkpoints. Get latest
  A->>G: Get latest
  A->>V: works, saves
  loop every few minutes
    G->>H: backup, by itself
  end
  A->>G: Save checkpoint, with a message
  A->>G: Upload
  A->>G: Finish and sign out
  G->>H: last backup, signs out
```

### When something goes wrong

| What happened | What she sees | What she presses |
|---|---|---|
| A try did not work out | "Undo changes" beside the list | Undo changes; afterwards "Bring them back" if she needed one of them |
| A checkpoint was a mistake | "Undo" beside it in History ◇ | Undo |
| Both changed the same lines | "Choose what to keep in 2 places" | Keep mine, keep Rohan's, keep both; or "Go back" |
| No internet | "Not since 12:50: GitHub cannot be reached. Gitbox keeps trying." Saving still works | Nothing |
| The code ran out | "Get a new code" | That |
| She closed Gitbox | The band "Gitbox is closed" | Opens it again |
| She closed the tab | Nothing is lost. Opening Gitbox again shows Home: "CampusEvents is open" ◇ | Show it |
| She finished on another PC | "You are no longer connected", with the reason and what is not backed up here | Connect again |
| The PC crashed | At the next start: "You have newer work" with "Bring it back" | Bring it back |
| Visual Studio made a repository | "Saving is paused" | Repair the folder ◇ |

### Another PC, another day

Home, Connect, choose CampusEvents, download. Then Work opens with state 5: "You have newer work from another PC". One press, and she is where she stopped.

### A project that is not on GitHub yet

Gitbox cannot create a project or take over a folder today. Home says so and leads through the way that works: create an empty project on GitHub, get it with Gitbox, copy the Visual Studio files into its folder, save a checkpoint. Taking over a folder directly is a later task (L-02).

## 6. Guidance, and when it appears

Hints appear once, one at a time. They are remembered for each **GitHub account**, not for the PC: on a shared Windows account the next person is a different beginner. With nobody connected they are shown. All of them can be read again under **Help** in the header.

| When, for the first time | Text | Goes when |
|---|---|---|
| A project is open and nothing has changed | Work in Visual Studio as always, and save there with Ctrl+S. Come back here to save a checkpoint. | a file has changed |
| Files have changed | A checkpoint keeps your project as it is now, so that you can come back to it. | a checkpoint is saved |
| A backup was made | Backed up means: safe on GitHub. Your team does not get it until you share. | she shares, or closes it |
| Visual Studio is open with the project | Visual Studio has a Git menu of its own. You do not need it; Gitbox does that part. | she closes it |

**Always there, on request:** "What is a checkpoint?", "What does Upload do?", "Who can see my backup?", "What does Combine do?", each beside its button, each two sentences.

**Help** is in the header at the same place in every view. It holds these explanations, the shortcuts, and "Copy a report for support".

## 7. States of each view

| View | Loading | Empty | Error | Done |
|---|---|---|---|---|
| Home | Rows in outline; projects appear one by one as they are read | The three steps | "Gitbox could not read this project", with the reason and "Try again", on its row only | Opens Work |
| Choose a project | Outline of five rows | "Gitbox cannot see a project of yours yet", why, and the message for the owner | No internet: "Try again" and "Paste an address" | Download starts |
| Download | What it is doing, how much, "Cancel" | – | What happened, that nothing was left behind, "Try again" | "CampusEvents is ready" |
| Work | Outline of headline, box and facts; after 3 seconds "Still reading the project" | State 11 or 12 | The three-part refusal, in place of the task | The result line |
| What changed | Outline of three rows | "Nothing has changed since your last checkpoint" | On its row only | – |
| History | Outline | "Your checkpoints will appear here. Save the first one on Work." | "Try again" | – |
| Combine | Outline | – | The three-part refusal, choices kept | "Rohan's work is in" |
| Finish | The steps, with the current one named | – | What stayed on this PC, with the way to save it | What is where |

## 8. Where today's functions go

Nothing that a student can do today is lost.

| Today | Tomorrow |
|---|---|
| File list with check boxes | "What changed", as pages. "Leave something out" shows the check boxes |
| Diff of all files, or of one | A row opens in place: before and now |
| Message box, "Save checkpoint", its review | At the top of Work, one press. The review appears only when there is something to decide |
| "Save in Visual Studio" | Fact 1, and in the save review |
| Upload, Get latest, Combine | Next step, and facts 3 and 4 |
| Undo changes | Beside the list |
| Bring back or delete an earlier backup | State 5 |
| Recovery snapshots: show, compare, restore, discard | History, beside the action that made them; "Restore into a new folder" in Details |
| Work areas (list) | Not shown to beginners until they can be used on the page (L-01) |
| Experience menu | Details |
| Notes from Gitbox, sandbox contract (Linux) | Details; unchanged for Linux modes |
| Databases | One line under "What changed" when there is one; the rest in Details |
| End session, remove the project | Finish and sign out |

## 9. Existing and future

| Ready in the engine: page and words only | Small addition in Go | Larger, or needs a decision |
|---|---|---|
| The task and the facts, states 3 to 10 and 12 | One function that names the state | Home in the browser |
| One-step save | A mark "nothing to decide" in the plan | List of projects from GitHub |
| Files as pages, before and now | Changes against the last checkpoint, new files included | Open in Visual Studio, show the folder |
| Finish with the warning first | Quiet check for new work, with names | Bring back in place |
| Gitbox is closed | "Undo the last checkpoint" on the page | Repair the folder |
| History from two existing lists | Hints remembered for each account | Opening the running page again |
| | | A window of its own instead of a browser tab, with an icon |
| | | Later: work areas, taking over a folder, a start without a console |

## 10. Addresses, titles and the keyboard

| | |
|---|---|
| **Addresses** | `#work`, `#history`, `#history/ID`, `#details`, `#combine`. The old ones (`#workbench`, `#activity`, `#inspector`) lead to the new ones |
| **Window title** | The state first, because the tab is narrow: "8 files to save, CampusEvents", "Rohan shared 2, CampusEvents", "CampusEvents" when all is done |
| **Back button** | Works between places. It never repeats an action |
| **Keyboard** | A link "Skip to the next step" first. One stop for each list, arrow keys inside. The heading of a new view receives the focus |
| **Shortcuts** | Ctrl+Enter in the message box saves the checkpoint. Ctrl+S on the page goes to the box instead of offering to save the web page. Nothing else is needed |

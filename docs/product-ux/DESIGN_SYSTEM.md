# Design system

How Gitbox should look, behave and speak for students. It grows out of the system that exists ("Archival Workbench", [`docs/ui/DESIGN.md`](../ui/DESIGN.md)) and changes only what the audit found to be in the way.

The pictures named `p1` to `p9` are **mock-ups of a proposal. Nothing in them is built.** They use Gitbox's own fonts and the values of section 3, and were drawn to test whether the design fits a lab screen.

## 1. In short

| Stays | Changes | Why |
|---|---|---|
| Paper, ink and one blue | Two colour values, for edges and for warnings | Today's edges cannot be seen well enough (UX-34) |
| IBM Plex Sans and Mono, from the program itself | Sans for everything except code and the GitHub code | Monospaced names make a student's project look like a terminal |
| Spacing in steps of 4 | A true 16-pixel base, controls 36 high, the main one 44 | Everything is 12.5 % smaller than intended (UX-21) |
| Flat surfaces, hairlines, no decoration | Two panes become one column | The main action left the screen (UX-01) |
| No pills, no nested cards, no emoji | Focus as an outline | Shadows vanish in high contrast (UX-24) |
| One script, plain CSS, no framework | About a dozen shared parts | Every screen builds its own today |

![Proposed Work view: headline, one text box, one main button, four facts, and what changed](img/p1-work.png)

*Proposal, 1280×800, the same eight files as in the audit. The Save button ends 218 pixels from the top. Today it is at 1,464.*

## 2. A new brief

The present brief describes a tool for experts who watch sandboxes. This text would replace section 1 of `docs/ui/DESIGN.md`.

> - **Purpose:** the place beside Visual Studio that answers "where is my work, and what do I do next?"
> - **Audience:** first, students new to Git on shared Windows PCs. Then developers on Linux, who choose more detail.
> - **Main task of each view:** Home, open a project. Work, do the next step. History, find or bring back something. Details, look underneath.
> - **Direction:** a well-kept notebook. Warm paper, dark ink, one blue for what can be pressed. Large plain sentences at the top, quiet rows below. Nothing moves unless the student did something.
> - **Type:** IBM Plex Sans for all language. IBM Plex Mono for code and for the GitHub code only. 24, 18, 16, 15, 13.
> - **Colour:** paper `#F5F4EF`, ink `#18191B`, blue `#1B4D7E`. Green, brown and red only for state, always with words.
> - **Shape:** 4 for controls, 8 for things that float. Lines before boxes. One shadow, only for what floats.
> - **Spacing:** 4, 8, 12, 16, 24, 32.
> - **Motion:** one fade for a new view, 180 ms. None with reduced motion.
> - **Icons:** a few of our own, one line width, never without a word.
> - **Voice:** says what is, then what to do. Uses names, days and file names. Never blames.
> - **Rejected:** two panes with a diff, because the main button left the screen. A dark theme first, because lecture rooms are bright. A component library, because one page does not need one.

## 3. Tokens

Only the lines that change. All other tokens stay. By the rules of the repository the spec changes first, then `tokens.css`, then the terminal's theme (section 9).

```css
/* Borders */
--border-strong: #7E796C;          /* was #B8B4A7 */

/* Semantic */
--state-warn: #8C5210;             /* was #9A5B13 */

/* Typography: the root is the browser's own size, 16px unless the user chose another */
--text-sm: 0.8125rem;              /* 13px: times, file names, hints. The smallest size */
--text-code: 0.875rem;             /* 14px: code. New */
--text-ui: 0.9375rem;              /* 15px: buttons, labels, rows, menus. New */
--text-base: 1rem;                 /* 16px: sentences and text boxes. Was 0.875rem */
--text-lg: 1.125rem;               /* 18px: section headings */
--text-xl: 1.5rem;                 /* 24px: the headline of a view */
--text-display: 2rem;              /* 32px: the GitHub code only. New */
/* --text-xs is removed */

/* Geometry */
--radius-control: 4px;             /* was 2px */
--radius-container: 8px;           /* was 4px: menus, dialogs, the QR picture */
--control-height: 2.25rem;         /* 36px. New */
--control-height-main: 2.75rem;    /* 44px. New */
--icon-size: 1.25rem;              /* 20px. New */

/* Layout */
--page-width: 60rem;               /* 960px, one column. New */
--fact-label: 8.5rem;              /* New */

/* Focus: an outline, not a shadow */
--focus-width: 2px;                /* New */
--focus-offset: 2px;               /* New */

/* The one shadow, for menus and dialogs */
--shadow-float: 0 4px 16px rgb(24 25 27 / 0.16);   /* New */
```

### Why these values

| Token | Checked | Result |
|---|---|---|
| `--border-strong` | Against all eight surfaces | 3.51 to 4.12 to 1. Today 1.68 to 1.97. The rule asks for 3 to 1 at the edge of a text box |
| `--state-warn` | Against all surfaces, and as the nearest of 256 terminal colours | 5.09 to 1 and 4.50 to 1. Today it fails on two surfaces, and the terminal's test carries an exception for it, which can go |
| Main button | Paper on blue | 8.28 to 1 |
| Text sizes | Mock-ups at 1280×800, 768, 360 and 320 wide, and at 200 % | No sideways scrolling; on Work the main button is in the first screen each time |
| Radius | Windows 11 uses 4 for controls and 8 for windows, menus and dialogs [1] | The page looks at home beside Visual Studio. Pleasant, not urgent |

`--border-strong` keeps its name. It is used for buttons, text boxes, one label and one hover line, so changing the value repairs all of them in one place.

**The root.** `html { font-size: var(--text-base) }` is the cause of the shrinking: every `rem` is counted from it. It becomes `100%`, and `body` gets `--text-base`. Then a student who sets larger text in the browser gets larger text here.

**No second accent, no new surface.** The eight surfaces and three inks are enough.

**Dark theme.** Not now. If it comes, it is a second set of values with its own contrast check, not an inversion.

## 4. Type, space and layout

| Role | Size, weight | Used for |
|---|---|---|
| Headline | 24, semibold, line 1.25 | The status sentence; the title of a view |
| Section | 18, semibold | "What changed", a project's name |
| Sentence | 16, regular, line 1.5 | Everything a student reads in full; text boxes |
| Control | 15, medium | Buttons, labels, rows, menus |
| Small | 13, regular | File names, times, hints. Never the only place for something important |
| Code | 14, Mono | Lines of code |
| GitHub code | 32, Mono, semibold | Read at arm's length, typed on a phone |

- **One column** of at most 960 pixels, in the middle of the window, text to the left. Sentences at most 65 characters wide.
- **Order:** header, headline, action, facts, list. The same at every width, so that a small window hides nothing.
- **Space says what belongs together:** 4 inside a pair (headline and its sentence), 16 between the parts of a block, 24 between a block and its edge, 32 before a new part of the page.
- **Surfaces:** the header lies lowest, the status block is raised by tone, the list lies on the page. A hairline between them, no boxes.
- **The status block stays in view** while the list scrolls, if the window is at least 640 pixels high. In lower windows, and at high zoom, it scrolls away as usual, so that it never covers what has the focus.
- **Breaks:** below 640 pixels (40 rem) boxes and buttons take the full width, and each fact puts its label above its text. No other breakpoint is needed.

![Narrow window: Work, Connect and the state after saving](img/p9-narrow.png)

*Proposal at 360 pixels, a browser docked beside Visual Studio.*

## 5. Parts

About a dozen functions in one file, in the style of today's `el()`. A screen may use only these.

### 5.1 Status block

The heart of the product. One per project, on Work, always first.

| | |
|---|---|
| **Holds** | A result line if something was just done; headline; one sentence; the action; four facts |
| **Words from** | One function in Go (`internal/uiview`), the same for page, terminal and project list |
| **One main button** | Chosen by the table in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md), section 3 |
| **Changes** | In place. The text box is never rebuilt while it has the keyboard. If the main button would change under the mouse, the change waits until the pointer has left it |
| **Announced** | A new headline is read out once, politely. File events are not |
| **Never** | A number without a noun, two main buttons, a colour without a word, "Safe" without a time |

![Proposal: not connected, with two facts that need a look](img/p3-not-connected.png)

*Two facts need a look. Each has a sign, words and the button that solves it. The main button does both things that are needed, in the right order.*

### 5.2 Buttons

| Kind | Looks | Use |
|---|---|---|
| **Main** | Blue, 44 high | One per view |
| **Other** | Paper with a visible edge, 36 high | An alternative of equal standing: "Finish anyway", "Keep mine" |
| **Quiet** | Underlined blue text, no edge, at least 28 high | Beside the thing it acts on: "Show", "Share", "Check for updates" |
| **Danger** | Red text and edge; red ground only inside a question about losing something | "Undo changes to 2 files" |

- A label is a verb and an object. Never "OK", "Yes", "Submit", "Continue" alone. The way out is "Cancel" or says what stays: "Keep my changes".
- **States:** hover changes the tone, pressed one step more, focus shows the outline. While it works, the label says so ("Saving…") and the button keeps its width.
- **Not possible now:** the reason stands beside it ("after 1 more choice"). If the reason can be removed, the button does that instead ("Connect and save checkpoint").
- **Icons:** none in buttons.

### 5.3 Text box

Label above, always visible. The box grows with the text up to five lines. No example text inside, because it is taken for an answer. A hint may stand below. **What is typed is never lost:** not by an event, a refusal, a pause or a change of view; it is cleared only when the checkpoint is saved. An empty box is not an error: Gitbox puts in a readable suggestion ("Register page, Events page") and the button works.

### 5.4 Facts

A list of name and value, in a fixed order. **Quiet** facts are plain text. A fact that **needs a look** has the attention sign, words, and a quiet button directly after it. Not a table, not cards, no dots.

### 5.5 What changed

One row for each page as Visual Studio knows it. The name first, then what happened to it, then the files. The row opens in place.

| Files | Row |
|---|---|
| `Register.aspx`, `.aspx.cs`, `.aspx.designer.cs` | Register page |
| `Site.Master` and its two | Master page |
| `Header.ascx` and its two | Header, part of a page |
| `Index.cshtml`, `.cshtml.cs` | Index page |
| `*.csproj`, `*.sln`, `packages.config` | Project file |
| `Web.config`, `appsettings.json` | Settings |
| `*.css`; `*.js`; pictures | Styles; Scripts; Pictures |
| `App_Data/*.mdf` | Database, with its own note |
| Anything else | The file's own name |

What happened: "new", "2 places", "deleted", "renamed from Event.aspx". A row that is not understood is shown as a file, never left out.

- **Opened:** each changed place as **Before** on grey and **Now** on green, with the file and line above. Red is not used: a changed line is not a mistake. New files show their content. No `@@`, no `index`, no `+++`.
- **More than 40 rows:** the first 40 and "Show 12 more".
- **"Leave something out"** shows check boxes, one for each row, so that a page stays whole.
- **At the advanced and expert levels** the opened row shows the diff as today.
- **Keyboard:** the list is one stop. Arrows move, Enter opens.

### 5.6 Result line

What was done, in the past tense, with its way back: *Saved: "Registration page" · Undo*. It stands at the top of the status block until the next change.

**There are no toasts.** The student is looking at Visual Studio when most things happen. A message that disappears would be missed, by screen readers too.

![Proposal: after a checkpoint, the next step is sharing](img/p2-after-saving.png)

### 5.7 Notes

One part with three tones. A note is at most three sentences.

| Tone | Ground | Sign | Use |
|---|---|---|---|
| Hint | none | none | One of the four hints for beginners |
| Look | Warn paper | Attention | Something needs a decision: "Register.designer.cs would be left out" |
| Stopped | Danger paper | Stop | An action did not happen: what, is it safe, what next, with the button |

The coloured bar at the left edge of today's notes goes. The tone of the paper and the sign are enough, and the bar is one of the patterns that `docs/UI-DESIGN-RULES.md` bans.

### 5.8 Explanation in place

A quiet button with a question, "What is a checkpoint?". It opens two sentences directly below and stays open until closed. Not a tooltip: tooltips cannot be reached on a touch screen, vanish when the pointer slips, and hide text that was worth writing.

**Tooltips** have one use: the exact time behind "today at 13:05".

### 5.9 Steps, and the GitHub code

![Proposal: connect GitHub in three steps with a QR picture](img/p4-connect.png)

- Numbers only for a true order. The current step is strong, finished ones show a check and their result ("Connected as asha-k").
- **The QR picture** is always the same, because the address is always the same. It is one path in the page's own file, 29 by 29 modules, with no library and no request. It keeps dark on light in every theme, or phones cannot read it.
- The code is Mono, 32, in two groups, and can be selected.
- Time in minutes, by the minute. In the last minute: "less than a minute". No counting seconds: they put pressure on somebody who is looking for a phone.
- When it runs out, the code gives way to "This code no longer works" and "Get a new code". An old code never stays on the screen.

### 5.10 Choosing in a clash

![Proposal: both versions with names, four choices, and a look at the result](img/p6-combine.png)

Yours on blue paper, the teammate's on warm paper, with the name above: this exists today and works. New are the name, the look at the result, and "Choose again". Side by side from 640 pixels, one below the other under that.

### 5.11 Dialogs and menus

- **A dialog only for a short question about losing or publishing something.** Everything longer is a view of its own, with "Go back". The browser's own `<dialog>` is used: it keeps the keyboard inside, closes with Esc and gives it back.
- The title is the question ("Remove CampusEvents from this PC?"), the text what happens and what is kept, the buttons the two outcomes ("Remove it", "Keep it"). The keyboard starts on the harmless one.
- **Menus** only where a narrow window needs them. Never for the main action.

### 5.12 Header

Project name, three places, Help, account, "Finish and sign out". It has 48 pixels, two rows in a narrow window. The current place has a line below and `aria-current`. The line is a border and not a shadow: in the mock-up the shadow vanished in high contrast.

### 5.13 The closed band

![Proposal: a band says that Gitbox is closed; the page below is pale and cannot be used](img/p8-closed.png)

Across the full width, above everything. The page below turns pale and inert, so that no old status can be read as true. It goes by itself when Gitbox answers again.

### 5.14 Waiting and empty

| Situation | Shown |
|---|---|
| Up to 1 second | Nothing new. The button already says "Saving…" |
| Over 1 second, with a known shape | The outline of what will come, in the tone of the recessed paper, without shimmer |
| Over 3 seconds | One sentence on what it is doing: "Still reading the project. It has 2,400 files." |
| Over 10 seconds, or a download | Progress with numbers, and "Cancel" |
| Nothing there | One sentence on what belongs here, and the button that brings it. Never an illustration |

![Proposal: Home with two projects](img/p5-home.png)

### 5.15 Icons

Twelve, 20 by 20, one line of 1.6, drawn for this page: check, attention, stop, information, phone, clock, person, two people, folder, file, arrow down (get), arrow up (share). They stand in a `<template>` in `index.html` and are copied from there, so they need no library, no address and no exception in the tests. In high contrast they take the text's colour. An icon always has its word beside it and is hidden from screen readers. **GitHub's logo is not used;** the word is enough.

## 6. Meaning of colour

| State | Sign | Colour | Example |
|---|---|---|---|
| Ordinary | – | ink | 8 changed files are in no checkpoint yet |
| Done | check, only in the result line and in steps | green | Saved |
| Needs a look | attention | brown | No. Your work is only on this PC |
| Stopped | stop | red | GitHub did not take it |
| Can be pressed | – | blue | |

In a sentence only the sign is coloured. The words stay in ink. Unsaved files are ordinary, not a warning: a page that warns all day is not read when it matters.

## 7. Behaviour

### When Gitbox asks

| Action | Asks? | Because |
|---|---|---|
| Save checkpoint | No. Only if something needs a decision: unsaved typing, part of a page left out, a very large file | It can be undone and nobody else sees it |
| Get latest, check for updates | No | Moves only forward, never over changes, a copy comes first |
| Share | No question. The button carries the number, the sentence says who will see it | The student chose it by its name |
| Bring in a teammate's work before sharing | One step of its own | The combined project should run once before others get it |
| Undo changes | One view: choose the rows, then one red button that names their number. No second question once "Bring them back" exists (T-04); until then the review stays | Work disappears from the screen |
| Finish | Only if something is only on this PC | Otherwise there is nothing to decide |
| Remove from this PC | Yes, with the check against GitHub | Files are deleted |

![Proposal: the one question on leaving, asked before and not after](img/p7-finish.png)

*Asked only when something is only on this PC.*

### After an action

1. The button answers at once.
2. The result line says what happened, in words that contain the student's own ("Registration page").
3. The headline shows the next step.
4. The keyboard goes to the new headline if the view changed, and otherwise stays where it was.

### Getting back

| | |
|---|---|
| **Undo beside the result** | For a checkpoint that is not shared, for getting the latest, and for undone changes |
| **Undo in History** | For all others, as far as the engine allows. What cannot be undone says so and why |
| **Always first a copy** | Bringing something back takes a copy too, so there is no wrong move |

### When something is refused

Three parts in this order, and a button: *GitHub cannot be reached. Your 3 checkpoints are safe on this PC. Check the internet connection.* **[ Try again ]**

Nothing is refused that could have been prevented. If Gitbox knows beforehand that an action cannot work, it offers the step that makes it work.

### Keyboard, mouse, motion

- Everything works with Tab, arrows, Enter, Space and Esc. Two shortcuts help: Ctrl+Enter saves the checkpoint from the text box; Ctrl+S goes to the text box, because students will press it.
- Hover never shows anything that cannot be had otherwise.
- The focus is an outline of 2 pixels at a distance of 2, in blue. **Nothing that matters is drawn as a shadow.**
- One fade for a new view, 180 ms, opacity and position only. Rows open without animation. With reduced motion nothing moves.

## 8. Language

**Shape of a sentence.** Status: what is, then why it matters or what to do. Result: past tense, the thing, the way back. Refusal: what, safe, next.

| Today | Proposed |
|---|---|
| Git does not know your name and email, which every checkpoint records. | Your first checkpoint needs your name. Connect GitHub, and Gitbox takes it from there. **[Connect and save checkpoint]** |
| Someone uploaded newer changes to main on GitHub (2 checkpoints you do not have). Get the latest first, then upload. | Rohan shared 2 checkpoints while you worked. **[Bring them in]** |
| Both you and GitHub have new checkpoints on main. Combine the two first; Gitbox does not combine work without asking. | You and Rohan both have new work. **[Combine]** |
| A recovery snapshot of them is kept; the recovery strip can bring them back. | Gitbox kept a copy. **[Bring them back]** |
| NOT on GitHub: 9 files with changes in no checkpoint. It is only on this PC. *(after ending)* | Your work is only on this PC. On a shared PC it can be gone tomorrow. **[Connect GitHub and back up]** *(before)* |
| Gitbox did not answer. It may have stopped; the terminal where it runs says why. | Gitbox is closed. Your files are on this PC. To go on, open Gitbox from the Start menu. |
| This session has ended. Sign in again with a new code from the terminal. | This page took a break. **[Open it again]** |
| This file is new and Git does not track it yet; saving a checkpoint adds it. | New page *(and its content)* |
| main is up to date with GitHub. | You have the newest version. Checked at 13:20. |
| Undo its changes with revert, or, before uploading, go back with reset. | **[Undo]** |
| That is neither a number from the list nor OWNER/REPO, such as octo/StudentWeb. | *(cannot happen: projects are chosen, not typed)* |

**Rules**

- Short words, short sentences. At most 20 words, one idea each. Written for people who read English as a further language.
- "You" for the student, names for others, "Gitbox" for the program. Never "we", never "please", never an apology, never an exclamation mark.
- Times: "today at 13:05", "yesterday at 16:40", "23 Dec at 16:40". 24 hours, no seconds, day before month.
- Numbers as digits, always with their noun: "2 checkpoints".
- Quotation marks for a student's own words, none for file names.
- **Long and unusual content:** names over 24 characters and paths are shortened in the middle, and the whole text is in Details. Paths may break anywhere; the mock-up overflowed at 320 pixels until they could. Messages of 500 characters show two lines and "Show all". Names and messages in other scripts get `dir="auto"`; Hindi and Urdu are part of the test content.

## 9. How it gets into the program

| Step | What | Check |
|---|---|---|
| 1 | `docs/ui/DESIGN.md`: the new brief, the tokens, the views for Managed Mode, the table of levels | Review by the owner |
| 2 | `tokens.css`, the same block, byte for byte | `internal/web/assets_test.go` |
| 3 | `internal/tui/theme/tokens.go`: the two colours; drop the exception for warnings | `theme_test.go` |
| 4 | `app.css` uses the new tokens; root at 100 %; body as high as the window | `assets_test.go`, and a look in a real browser |
| 5 | The parts of section 5 in a file of their own | `pagecheck.mjs`, one scenario for each part |
| 6 | The views, one after another | Real browser at 360, 768, 1280×800 and 1440; high contrast; 200 % |

**New decisions this needs:** the new brief and audience; the two radii; the QR picture; "Before and Now" instead of a diff for beginners; hints and level remembered for each GitHub account.

**Linux modes** keep their labels and their level of detail. They share the parts, sizes, colours and the single column. Their own rows (sandbox, isolation) stay in the header and in Details.

## 10. Checked against the rules of the repository

`docs/UI-DESIGN-RULES.md`, applied to the mock-ups:

| Rule | Result |
|---|---|
| No default fonts, one accent, no pure black or white | Kept |
| No gradients, glass, glow, dots, pills, badges, emoji | None used |
| No cards in cards, containers only where they group | One raised block, one list; boxes only around code and the QR picture |
| No thick coloured edge at one side | Removed from notes |
| One main button per view | One in each mock-up, none on Connect, where the action is on the phone |
| No filler, verb and object on buttons | Checked line by line |
| Hierarchy before boxes | 24, 18, 16, 15, 13, and position |
| Text at least 4.5 to 1, edges at least 3 to 1 | Computed for all pairs |
| 360 wide and up | Drawn at 1280, 768, 360 and 320. Nothing hidden; the account moves to Details below 640 |
| Focus | Visible on 15 of 15 stops in emulated high contrast. Today 2 of 16 |

**Not checked:** a real Windows contrast theme, a screen reader on the new structure, a phone's camera on the QR picture (its content was read back by a program), and students.

## Source

1. Microsoft Learn, [Geometry in Windows 11](https://learn.microsoft.com/en-us/windows/apps/design/signature-experiences/geometry), read on 24 December 2026

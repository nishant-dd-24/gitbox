# Design system

How Gitbox should look, move, behave and speak. It keeps the character of the system that exists ("Archival Workbench", [`docs/ui/DESIGN.md`](../ui/DESIGN.md)): paper, ink, one blue, IBM Plex. It replaces what was made for experts reading telemetry.

The pictures named `p1` to `p11` are **mock-ups of a proposal. They were made before anything was built.** They use Gitbox's own fonts and load exactly the token block of section 3, in both themes.

![Proposed Work view, light: headline, one text box with the main button, what changed, and four facts at the right](img/p1-work-light.png)

*Proposal, light, 1280×800, the same eight files as in the audit. The Save button ends 303 pixels from the top. Today it is at 1,464.*

![The same view, dark](img/p2-work-dark.png)

*Proposal, dark. Not an inversion: a second set of values with its own contrast check.*

## 1. In short

| Stays | Changes | Why |
|---|---|---|
| Paper, ink and one blue | Neutrals almost without colour, and a dark theme designed together with the light one | Calmer, and equally good at noon in a lecture room and at night |
| IBM Plex Sans and Mono, five files inside the program | Sans for everything except code and the GitHub code | Monospaced names make a student's project look like a terminal |
| Spacing in steps of 4 | A true 16-pixel base, a headline of 28 | Everything is 12.5 % smaller than intended today (UX-21) |
| Hairlines, no decoration | Two panes of equal weight become one task with a quiet column of facts | The main action left the screen (UX-01) |
| No pills, no nested cards, no emoji | Focus as an outline, edges that can be seen | Shadows vanish in high contrast (UX-24, UX-34) |
| One script, plain CSS, no framework | About a dozen shared parts | Every screen builds its own today |

## 2. Direction: quiet confidence

Premium quality comes from precision, not from effects. A first-semester student should feel at ease within seconds, and an experienced developer should find nothing sloppy. Both notice the same things: whether edges line up, whether text is easy to read, whether a press answers at once.

### Five rules that can be checked

1. **One thing raised, one thing filled.** In each view only the message box stands above the page, and only one button is filled with blue. Everything else is type, space and hairlines.
2. **One grid.** Distances come from eight steps, control heights from three (40, 36, 28), corners from two. A value outside the tokens is an error, and the present test already finds it.
3. **Type carries the order.** Size first, then weight, then tone. Lines only between parts, boxes only around code and the QR picture.
4. **A sign only where it adds something.** Six signs exist (section 6.13). None in buttons, none above headings, none for file types.
5. **It answers at once, then keeps still.** Every press is visible in the same moment. Nothing moves unless the student did something.

### What was considered and left out

| Idea | Why not |
|---|---|
| The four facts as cards | Four equal boxes say that all four matter equally. In a list, the one that needs a look stands out |
| A side bar, as in Linear or Notion | Gitbox has three places and one project. A bar would take 240 pixels beside Visual Studio to hold three words |
| A command menu as the main way, as in Raycast | A beginner cannot type the name of something unknown. Possible later as an extra (L-06) |
| Blur, glass, gradients, glow | They carry no information. The page cannot use Windows' own materials, and an imitation looks like one |
| A mascot, illustrations, confetti | Friendly for a day, childish after a week. The sentences do this work |
| A new display typeface | Plex has enough character at 28 semibold. A new file would need a review and make the program larger |
| A terminal look | It says "for experts" before anything is read |

### What we take from others

| From | Taken | Left |
|---|---|---|
| **Linear** [2] | A theme grows from very few values in a colour space that matches the eye. Neutrals with less blue, stronger text, edges that line up | Density, and a keyboard-first way of working |
| **Raycast** [3] | The action and its key stand together at the foot of the box. Signs with one line width. The feeling of speed | Typing to find an action |
| **Notion** (from use; we found no page about its design to cite) | An empty place says what to write there. Extra functions appear when asked for | Freedom to build anything: our student wants one next step |

### A new brief

This text would replace section 1 of `docs/ui/DESIGN.md`.

> - **Purpose:** the place beside Visual Studio that answers "where is my work, and what do I do next?"
> - **Audience:** first, students new to Git on shared Windows PCs. Then developers on Linux, who choose more detail.
> - **Main task of each view:** Home, open a project. Work, do the next step. History, find or bring back something. Details, look underneath.
> - **Direction:** quiet confidence. Paper and ink by day, ink and paper by night, one Prussian blue for what can be pressed. A large plain sentence at the top, quiet rows below.
> - **Type:** IBM Plex Sans for all language: 28, 18, 16, 15, 13. IBM Plex Mono for code (14) and the GitHub code (32) only.
> - **Colour:** light `#FAF9F7` and `#18191B`, dark `#161719` and `#EAE9E6`. Green, brown and red only for state, always with words.
> - **Shape:** 6 for controls, 10 for what holds them. Space before lines, lines before boxes. A shadow only for the message box, menus and dialogs.
> - **Spacing:** 4, 8, 12, 16, 24, 32, 48, 80.
> - **Motion:** 120 ms for an answer, 180 ms for a new view, none with reduced motion. Only tone, opacity and transform.
> - **Icons:** six signs, one line width, never without a word.
> - **Voice:** says what is, then what to do. Uses names, days and file names. Never blames.
> - **Rejected:** two equal panes, because the main button left the screen. Cards, a side bar, a component library, because one page with three places needs none.

## 3. Tokens

The complete block. It would replace the one in section 2 of `docs/ui/DESIGN.md` and `tokens.css`, byte for byte. Each colour is one line with both themes.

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

### How the colours are made

- **Neutrals** come from two hues: paper (95 in OKLCH) for light grounds and for text on dark, ink (264) the other way round. Their colour strength is at most 0.01: enough to be warm, too little to look coloured.
- **The ink of the light theme is the ground of the dark one.** This is Gitbox's own trait and it costs nothing.
- **The accent has two jobs and therefore two values in the dark:** light blue for words and focus, a deeper blue as the ground of the main button. In the light theme one value does both.
- **`light-dark()`** keeps both values in one line and follows `color-scheme`, so scroll bars and system controls follow too. It works from Edge and Chrome 123 and Firefox 120 [4]; the test PC has Edge 159.

### Checked

| What | Needed | Light | Dark |
|---|--:|--:|--:|
| Every ink on every ground, lowest value | 4.5 | 5.18 | 6.21 |
| Main text on the page | 4.5 | 16.7 | 14.8 |
| Words on the main button; under the pointer | 4.5 | 8.35; 11.00 | 5.26; 4.70 |
| Words on the red button | 4.5 | 6.29 | 5.28 |
| Edge of a text box, on page and box | 3 | 3.25; 3.39 | 3.83; 3.49 |
| Focus line, on page and box | 3 | 8.28; 8.64 | 8.85; 8.05 |
| Every ink as the nearest of a terminal's 256 colours | 4.5 | 4.94 | 5.55 |

- Today the edge of the text box has 1.88, and the warning colour fails on two grounds, for which `theme_test.go` carries an exception. The exception can go.
- `--border-soft` (1.57 on the light page) is for buttons only. A button is recognised by its words, so the standard asks nothing of its edge.
- Text boxes never stand on `--bg-hover`, where the edge would have only 2.84.

**The root size.** `html { font-size: var(--text-base) }` is the cause of the shrinking: every `rem` is counted from it. It becomes `100%`, and `body` gets `--text-base`. A student who sets larger text in the browser then gets larger text here.

## 4. Type, space and layout

### Type

| Role | Size and weight | Used for |
|---|---|---|
| Headline | 28 semibold, line 1.2, slightly tighter; 24 below 640 pixels | The status sentence; the title of a view. One per view |
| Section | 18 semibold | "What changed", a project's name |
| Sentence | 16 regular, line 1.5 | Everything read in full; text boxes |
| Control | 15 medium, the main button semibold | Buttons, rows, facts, menus |
| Small | 13 | File names, times, hints. Never the only place for something important |
| Code | 14 Mono | Lines of code |
| GitHub code | 32 Mono semibold | Read at arm's length, typed on a phone |

- Within one size, two tones make the order: `--ink-primary` for what is, `--ink-secondary` for what explains it.
- Headlines break into lines of equal length (`text-wrap: balance`), sentences without a lonely last word (`pretty`). Browsers that do not know this lose nothing.
- Figures that stand below each other have equal width. No capitals for emphasis, no italics.

### Space says what belongs together

| Step | Between |
|---|---|
| 4 | A headline and its sentence; a name and its value |
| 8 | A sign and its word; the box and its button |
| 12 | Neighbouring buttons; the columns of a row |
| 16 | A result line and the headline; the edge of a narrow window |
| 24 | A block of words and the action that follows from it |
| 32 | The page and its edge; sections in a view of one column |
| 48 | The parts of Work; the top of every view |
| 80 | The task and the facts beside it |

### Layout

| Window | Work | Header |
|---|---|---|
| From 960 | Two columns: the task (headline, box, what changed) and, 296 wide, the facts. The page is at most 1056 wide | One row, 56 high |
| 640 to 959 | One column: headline, box, facts, what changed. A fact is one line | Below 768 two rows; the account moves to Details |
| Below 640 | The same order. The main button takes the full width, a fact has two lines | Two rows |

- The order is the same at every width, and nothing is hidden. Other views have one column of 704.
- Rows are 40 high. Names, files and results start at fixed columns, so that the eye runs down a straight edge.
- **The facts stay in view** while a long list scrolls, if the window is at least 960 wide and 640 high. They have a column of their own and cover nothing. The task scrolls away as usual: a fixed message box would take 300 of 800 pixels and hide what has the focus.

![Narrow windows: Work in light and dark, Connect, and History](img/p11-narrow.png)

*Proposal at 360 pixels, a browser docked beside Visual Studio.*

### Shape and height

- **6** for what is pressed, **10** for what holds it: the message box, menus, dialogs, the QR picture. Windows 11 uses 4 and 8 [1]; ours are 2 larger because our controls and text are larger too. Nothing is rounder than 10.
- **Three levels:** the page; the message box, with a shadow that is felt rather than seen; menus and dialogs, which float. In the dark theme a higher level is lighter, because shadows can hardly be seen there.
- **Nothing that matters is drawn as a shadow.** It would vanish in high contrast.

## 5. Three themes

| | |
|---|---|
| **Light and dark** | Gitbox follows Windows. Details has the choice "Same as Windows, light, dark", remembered with the GitHub account, because a lab PC has one Windows account for everybody |
| **Contrast themes of Windows** | The third theme. The browser puts in the student's own colours. Gitbox makes sure that nothing is lost: edges are borders, the chosen place has a border, signs take the colour of the text, the QR picture stays dark on light |
| **No flash** | The server writes the choice into the page it sends. Until then the system's setting counts, without any script |
| **Both are finished together** | No view is done in one theme only. The check in a real browser (F-09) runs in both |

![History, dark](img/p7-history.png)

*Proposal: History in the dark theme.*

## 6. Parts

About a dozen functions in one file, in the style of today's `el()`. A screen may use only these.

### 6.1 The Work view

| Part | Holds |
|---|---|
| **Result line** | What was just done, with its way back. Only when there is something |
| **Headline and sentence** | The state, from one function in Go (`internal/uiview`) that all interfaces share |
| **Action** | The message box, or one main button. Chosen by the table in [INFORMATION_ARCHITECTURE.md](INFORMATION_ARCHITECTURE.md), section 3 |
| **Where your work is** | Four facts |
| **What changed** | Rows |

It changes in place. The text box is never rebuilt while it has the keyboard. If the main button would change under the pointer, the change waits until the pointer has left it. A new headline is read out once, politely.

**Never:** a number without a noun, two main buttons, a colour without a word, "Safe" without a time.

**There are no cards and no panels.** The message box is the only box, because it is the only thing to fill in.

### 6.2 Buttons

| Kind | Looks | Use |
|---|---|---|
| **Main** | Filled blue, 40 high, 16 at the sides | One per view |
| **Other** | Raised paper with a soft edge, 36 high, 12 at the sides | An alternative of equal standing: "Finish anyway", "Keep mine" |
| **Small** | The same, 28 high, text 13 | Beside the fact or event it acts on: "Upload", "Undo" |
| **Quiet** | Blue words, no edge, 36 high | A side path: "Undo changes", "See what is in them" |
| **Danger** | Red words and edge; filled red only inside a question about losing something | "Undo changes to 2 files" |

- **Buttons in one row share one height.** In a list of projects the main one is distinguished by its colour alone.
- A label is a verb and an object. Never "OK", "Yes", "Submit", or "Continue" alone. The way out is "Cancel" or says what stays: "Keep my changes".
- **States:** pointer, one tone further; pressed, the button gives way slightly; focus, a line of 2 at a distance of 2; busy, "Saving…" in the same width.
- **Not possible now:** the reason stands beside it ("after 1 more choice"). If the reason can be removed, the button does that instead ("Connect and save checkpoint").

### 6.3 The message box

One box for one thought: the question "What did you do?", the text, and the button that saves it. The label stays visible. The text grows by itself (`field-sizing: content`; the page may not set styles from its script, and a browser without it shows three lines).

- **At the foot, left:** for a first checkpoint one sentence, "You can always come back to a checkpoint." Later only the key, "Ctrl+Enter".
- **The whole box shows the focus** while somebody types, so it is clear what the button will save.
- **What is typed is never lost:** not by an event, a refusal, a pause or a change of view. It is cleared only when the checkpoint is saved.
- An empty box is not an error. Gitbox puts in a readable suggestion ("Register page, Events page"), and the button works.
- No example text inside the box: it is taken for an answer.

### 6.4 Where your work is

![Proposal: not connected, with two facts that need a look](img/p4-not-connected.png)

*Two facts need a look. Each has a sign, words, and the button that solves it. The main button does both things that are needed, in the right order.*

Four facts in a fixed order: Saved, Backed up, Uploaded, From the team. Three signs: ✓ done, ○ still to do, and a triangle for "needs a look". The value always says it in words, with its time.

- "Still to do" is an ordinary part of a working day and stays quiet. Only the triangle has colour and asks for something.
- **No line joins the four.** It would promise an order, and there is none: work can be backed up while nothing is saved.
- Not known is said as such: "Not checked since 12:50".

### 6.5 What changed

One row for each page as Visual Studio knows it: an arrow, the name, its files, what happened. The row opens in place.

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

What happened: "New", "2 places", "Deleted", "Renamed from Event.aspx". A row that is not understood is shown as a file, never left out.

- **Opened:** each changed place as **Before** on grey and **Now** on green, with the file and line above. Red is not used: a changed line is not a mistake. New files show their content. No `@@`, no `index`, no `+++`.
- **More than 40 rows:** the first 40 and "Show 12 more".
- **"Leave something out"** shows check boxes, one for each row, so that a page stays whole.
- **At the advanced and expert levels** the opened row shows the diff as today.
- **Keyboard:** the list is one stop. Arrows move, Enter opens.

### 6.6 Result line

![Proposal: after a checkpoint, the next step is sharing](img/p3-after-saving.png)

What was done, in the past tense, with its way back: *Saved "Registration page" [Undo]*. It stands above the headline until the next change. No coloured band: the check mark is enough.

**There are no toasts.** The student is looking at Visual Studio when most things happen. A message that disappears would be missed, by screen readers too.

### 6.7 Notes

At most three sentences, in one of three tones.

| Tone | Ground | Sign | Use |
|---|---|---|---|
| Hint | none | none | One of the four hints for beginners |
| Look | Warm paper | Triangle | Something needs a decision: "Register.designer.cs would be left out" |
| Stopped | Red paper | Stop | An action did not happen: what, is it safe, what next, with the button |

The coloured bar at the left edge of today's notes goes. The ground and the sign are enough, and the bar is one of the patterns that `docs/UI-DESIGN-RULES.md` bans.

### 6.8 Explanations and tooltips

A quiet button with a question: "What is a checkpoint?" It opens two sentences directly below and stays open until closed.

**Tooltips** have one use, the exact time behind "today at 13:05". They cannot be reached on a touch screen, vanish when the pointer slips, and hide text that was worth writing.

### 6.9 Steps, and the GitHub code

![Proposal: connect GitHub in three steps with a QR picture](img/p5-connect.png)

- Numbers only for a true order. A finished step shows a check and its result ("Connected as asha-k").
- **The QR picture** is always the same, because the address is always the same. It is one path in the page's own file, 29 by 29 modules, with no library and no request. It keeps dark on light in every theme, or phones cannot read it.
- The code is Mono, 32, in two groups, and can be selected.
- Time in minutes, by the minute. In the last one: "less than a minute". Counting seconds puts pressure on somebody who is looking for a phone.
- When it runs out, the code gives way to "This code no longer works" and "Get a new code". An old code never stays on the screen.

### 6.10 Choosing in a clash

![Proposal: both versions with names, choices, and a look at the result](img/p8-combine.png)

"Yours" and "Rohan's", both on the same paper, because neither is better. Each finished place can be looked at and chosen again. Side by side from 640 pixels, one below the other under that.

### 6.11 Lists: projects and History

![Proposal: Home with two projects](img/p6-home.png)

Hairlines between projects, because each is a thing of its own. No lines between events, because they are a sequence: time, person, what happened, and at the right what can be done about it. Checkpoints are medium, everything else is regular, so the student's own words stand out.

### 6.12 Header, dialogs, menus

- **Header:** project name, three places, Help, account, "Finish and sign out". The current place has a tinted ground, `aria-current`, and a border that only a contrast theme shows. In an earlier mock-up a shadow marked it and vanished in high contrast.
- **A dialog only for a short question about losing or publishing something.** Everything longer is a view of its own, with "Go back". The browser's own `<dialog>` is used: it keeps the keyboard inside, closes with Esc and gives it back. The title is the question ("Remove CampusEvents from this PC?"), the buttons are the two outcomes ("Remove it", "Keep it"), and the keyboard starts on the harmless one.
- **Menus** only where a narrow window needs them. Never for the main action.

### 6.13 Signs

Six: done, to do, look, stop, and the two arrows of a row. 18 by 18 (24 beside a headline), one line of 1.6 with round ends, drawn for this page. They stand in a `<template>` in `index.html` and are copied from there, so they need no library, no address and no exception in the tests. Each has its word beside it and is hidden from screen readers. **GitHub's logo is not used;** the word is enough.

**Gitbox's own icon** is new and needed, because the taskbar shows a globe today (section 11). Direction: the "done" sign in paper white on a square of Prussian blue, corners in the same relation as our controls, with no letter and no branch symbol. It must be told apart at 16 pixels beside Visual Studio's.

### 6.14 The closed band

![Proposal: a band says that Gitbox is closed; the page below is pale and cannot be used](img/p10-closed.png)

Across the full width, above everything. The page below turns pale and inert, so that no old status can be read as true. It goes by itself when Gitbox answers again.

### 6.15 Waiting and empty

| Situation | Shown |
|---|---|
| Up to 0.3 seconds | Nothing. The button already says "Saving…" |
| Longer, with a known shape | The outline of what will come, in the tone of the recessed paper, without shimmer |
| Over 3 seconds | One sentence on what it is doing: "Still reading the project. It has 2,400 files." |
| Over 10 seconds, or a download | Progress with numbers, and "Cancel" |
| Nothing there | One sentence on what belongs here, and the button that brings it. Never an illustration |

## 7. Small movements

They answer a press or show where something came from. None is decoration.

| Moment | What is seen | Time |
|---|---|--:|
| The pointer is over something that can be pressed | Its tone changes at once and fades back afterwards | 0; back 120 ms |
| A press, by mouse or key | The button gives way slightly (98.5 %) | 0; back 120 ms |
| Saving, sharing, getting | The label becomes "Saving…". A second press does nothing | 0 |
| It worked | The result line appears, its check mark grows from 80 % | 180 ms |
| The headline changes | The new one fades in, in place | 120 ms |
| A row opens | The arrow turns and the text fades in. The height is not animated | 120 ms |
| Another view | Fades in and rises by 4 pixels | 180 ms |
| Something was copied | "Copy the code" becomes "Copied" | for 2 s |
| A file is saved in Visual Studio | The number and the row change, without movement | – |

- Only tone, opacity and transform are animated. Nothing loops, bounces or waits for an animation to end.
- **The width stays** while the label changes, because both labels lie on top of each other in the button and only one is visible. No script sets a size.
- With reduced motion both times are 0 and nothing grows or rises. Every state remains recognisable.

## 8. Meaning of colour

| State | Sign | Colour | Example |
|---|---|---|---|
| Ordinary, still to do | circle | grey | 8 files are in no checkpoint yet |
| Done | check | green | Saved |
| Needs a look | triangle | brown | No. Your work is only on this PC |
| Stopped | stop | red | GitHub did not take it |
| Can be pressed | – | blue | |

Only the sign is coloured. The words stay in ink. Unsaved files are ordinary, not a warning: a page that warns all day is not read when it matters.

## 9. Behaviour

### When Gitbox asks

| Action | Asks? | Because |
|---|---|---|
| Save checkpoint | No. Only if something needs a decision: unsaved typing, part of a page left out, a very large file | It can be undone and nobody else sees it |
| Get latest, check for updates | No | Moves only forward, never over changes, a copy comes first |
| Upload | No question. The button carries the number, the sentence says who will see it | The student chose it by its name |
| Bring in a teammate's work before sharing | One step of its own | The combined project should run once before others get it |
| Undo changes | One view: choose the rows, then one red button that names their number. No second question once "Bring them back" exists (T-04); until then the review stays | Work disappears from the screen |
| Finish | Only if something is only on this PC | Otherwise there is nothing to decide |
| Remove from this PC | Yes, with the check against GitHub | Files are deleted |

![Proposal: the one question on leaving, asked before and not after](img/p9-finish.png)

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

### Keyboard and mouse

- Everything works with Tab, arrows, Enter, Space and Esc. Two shortcuts help: Ctrl+Enter saves the checkpoint from the text box; Ctrl+S goes to the text box, because students will press it.
- Hover never shows anything that cannot be had otherwise. No double click, no right click, no dragging.

## 10. Language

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
| This file is new and Git does not track it yet; saving a checkpoint adds it. | New *(and its content)* |
| main is up to date with GitHub. | You have the newest version. Checked at 13:20. |
| Undo its changes with revert, or, before uploading, go back with reset. | **[Undo]** |
| That is neither a number from the list nor OWNER/REPO, such as octo/StudentWeb. | *(cannot happen: projects are chosen, not typed)* |

**Rules**

- Short words, short sentences. At most 20 words, one idea each. Written for people who read English as a further language.
- "You" for the student, names for others, "Gitbox" for the program. Never "we", never "please", never an apology, never an exclamation mark.
- Times: "today at 13:05", "yesterday at 16:40", "23 Dec at 16:40". 24 hours, no seconds, day before month.
- Numbers as digits, always with their noun: "2 checkpoints".
- Quotation marks for a student's own words, none for file names.
- **Long and unusual content:** names over 24 characters and paths are shortened in the middle, and the whole text is in Details. Paths may break anywhere; a mock-up overflowed at 320 pixels until they could. Messages of 500 characters show two lines and "Show all". Names and messages in other scripts get `dir="auto"`; Hindi and Urdu are part of the test content.

## 11. A window of its own

A browser tab among twenty others is not a desktop application. Edge can show a page in a window without tabs and address bar. It is part of Windows 11, so nothing has to be installed.

![Today's page in an Edge window of its own on Windows 11](img/18-own-window.png)

*Not a mock-up: today's page, opened this way in the test PC. It signs in as usual. The globe in the taskbar is there because the page has no icon.*

| | |
|---|---|
| **How** | `msedge.exe --app=…` with today's launch file, 1180 by 740 at first. If Edge is missing or refuses, the default browser opens as today |
| **What it needs** | An icon (section 6.13), and the state in the window's title, because the taskbar shows it |
| **Careful** | Microsoft's pages describe "Install this site as an app" but not this switch. The page must therefore remain complete in an ordinary tab |
| **Not wanted** | A shell with a browser of its own, such as Electron: a second program to update, many times the size of Gitbox, and no gain for a student |

Task S-13. It comes after the page itself is right.

## 12. How it gets into the program

| Step | What | Check |
|---|---|---|
| 1 | `docs/ui/DESIGN.md`: the new brief, the token block, the views for Managed Mode, the table of levels | Review by the owner |
| 2 | `tokens.css`, the same block, byte for byte | `internal/web/assets_test.go`, unchanged |
| 3 | `internal/tui/theme/tokens.go`: the light values and the four new names (`--border-soft`, `--button-bg`, `--button-hover`, `--button-danger`). The terminal keeps the light theme | `theme_test.go` learns to read `light-dark(#…, #…)`, checks the second values for contrast as well, and loses its exception for warnings |
| 4 | `app.css` uses the new tokens; root at 100 %; body as high as the window | `assets_test.go`, and the check in a real browser |
| 5 | The parts of section 6 in a file of their own | `pagecheck.mjs`, one scenario for each part |
| 6 | The views, one after another, each in both themes | Real browser at 360, 768, 1280×800 and 1440; high contrast; 200 % |

`--text-xs`, `--rail-width`, `--gate-max-width` and `--focus-ring` are not in the new block. They go together with the last view that uses them, so step 2 comes last for those four.

**New decisions this needs:** the brief and audience; the token block with a dark theme; corners of 6 and 10; the QR picture; "Before and Now" instead of a diff for beginners; hints, level and theme remembered for each GitHub account; a window of its own.

**Linux modes** keep their labels and their level of detail. They share the parts, sizes, colours and both themes. Their own rows (sandbox, isolation) stay in the header and in Details.

### Before a view is finished

1. Cover everything except the headline and the main button. Is it clear what to do?
2. One filled button, one raised box, no third size of corner.
3. Left edges line up: count them. More than three in a column means something is off.
4. Both themes side by side: nothing is heavier or fainter in one of them.
5. Pointer, pressed, focus, busy, not possible: each state looked at, for each control.
6. No content, one row, 40 rows, a message of 500 characters, a file name of 120.
7. 360, 768, 1280 and 1440 wide; 200 % text; a contrast theme.
8. Take one thing away. If nobody misses it, it stays away.

## 13. Checked against the rules of the repository

`docs/UI-DESIGN-RULES.md`, applied to the mock-ups:

| Rule | Result |
|---|---|
| No default fonts, one accent, no pure black or white | Kept, in both themes |
| No gradients, glass, glow, dots, pills, badges, emoji | None used. The circle for "still to do" stands beside its words and marks real state |
| No cards in cards, containers only where they group | One raised box; lines around code and the QR picture |
| No thick coloured edge at one side | Removed from notes |
| One main button per view | One in each mock-up; none on Connect, where the action is on the phone, and none in History |
| No filler, verb and object on buttons | Checked line by line |
| Hierarchy before boxes | 28, 18, 16, 15, 13, and position |
| Text at least 4.5 to 1, edges of fields at least 3 to 1 | Computed for all pairs, both themes |
| 320 wide and up | Measured at 320, 360, 640, 768, 1024, 1280 and 1440: no sideways scrolling, nothing hidden |
| The main button on Work | Ends at 303 from 768 pixels up, at 407 on 360 and 320 |
| Focus | Visible on 10 of 10 stops in emulated high contrast, light and dark. Today 2 of 16 |

**Not checked:** a real Windows contrast theme, a screen reader on the new structure, a phone's camera on the QR picture (its content was read back by a program), and students. At 200 % text the button of the longest state ("Connect and save checkpoint") ends 17 pixels below the first screen.

## Sources

Read on 24 December 2026.

1. Microsoft Learn, [Geometry in Windows 11](https://learn.microsoft.com/en-us/windows/apps/design/signature-experiences/geometry)
2. Linear, [How we redesigned the Linear UI](https://linear.app/now/how-we-redesigned-the-linear-ui)
3. Raycast, [A fresh look and feel](https://www.raycast.com/blog/a-fresh-look-and-feel)
4. MDN, [`light-dark()`](https://developer.mozilla.org/docs/Web/CSS/Reference/Values/color_value/light-dark), and its [data on browser support](https://github.com/mdn/browser-compat-data/blob/main/css/types/color.json)

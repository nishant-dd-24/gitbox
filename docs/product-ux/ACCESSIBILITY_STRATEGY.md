# Accessibility strategy

Who must be able to use Gitbox, how far the page is from WCAG 2.2 at level AA, how it becomes approachable for people with little computer experience, and how that is checked.

## 1. In short

- **The base is good.** Headings, landmarks, labels, text contrast (at least 4.5 to 1), reflow at 320 pixels and 200 % text all pass.
- **Four requirements fail today:** the edge of the text box is too faint, a pause ends the page without a warning, a message must be typed again after a refusal, and the keyboard loses its place when files change. In high contrast the focus cannot be seen at 14 of 16 stops.
- **The larger barrier is not in the standard.** A student who meets every technical requirement may still not know what to do. So this strategy has two halves of equal weight: the standard (section 3) and understanding (section 4).
- **The new design was checked while it was drawn:** contrast for every pair in the light and the dark theme, focus in high contrast at 10 of 10 stops, no sideways scrolling down to 320 pixels.
- **Everything needed for the pilot is in phases 1 to 3** of the roadmap. It is not a phase of its own at the end.

## 2. For whom

| Person | In the lab | What helps |
|---|---|---|
| Has never used a terminal or Git, and little beyond a phone | Common; the first user | One next step, words from daily life, nothing to memorise |
| Reads English as a further language | Common, to be confirmed with the teacher | Short sentences, one word for one thing, no idioms |
| Reads slowly, has dyslexia | In every class | 16-pixel sentences, short lines, no blocks of capitals, no pure black on pure white |
| Is easily distracted, or stressed before a deadline | Everybody, sometimes | Nothing moves, no countdown in seconds, no message that vanishes |
| Low vision, or a dim projector and glare | Some; the room decides | Contrast, visible edges, 200 % text, contrast themes, a light and a dark theme of equal quality |
| Cannot tell red from green | Some, often without knowing it | Words and signs, never colour alone |
| Uses the keyboard only, or a worn trackpad | Some | Visible focus, few stops, targets of at least 28 pixels |
| Uses a screen reader | Rare, but must not be shut out | Names, headings, quiet announcements |

## 3. The standard: WCAG 2.2, levels A and AA

"Today" is measured on the running page unless marked otherwise. Task numbers refer to [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md).

### Not met

| Criterion | Today | What to do | Task |
|---|---|---|---|
| **1.4.11** Non-text contrast (AA) | The edge of the message box has 1.88 to 1; 3 to 1 is needed | New values: 3.25 on the page and 3.39 inside the box in the light theme, 3.83 and 3.49 in the dark one | F-06, F-13 |
| **2.2.1** Timing adjustable (A) | The page ends after 30 minutes without a click or a saved file, with no warning and no way to extend | The page stays open while somebody uses the PC. If it closes, one click opens it again with nothing lost | F-12 |
| **2.4.3** Focus order (A) | When Visual Studio saves, the focus falls back to the start of the page | Update in place; never rebuild a part that has the focus | F-02 |
| **3.3.7** Redundant entry (A) | After a refused save the message must be typed again | The text stays until the checkpoint is saved | F-08 |

### At risk

| Criterion | Today | What to do | Task |
|---|---|---|---|
| **2.4.7** Focus visible (AA) | Clear in the normal theme. In emulated high contrast 14 of 16 stops show nothing | An outline instead of a shadow | F-06 |
| **3.3.8** Accessible authentication (AA) | GitHub's code has to be copied by hand from the screen to the phone. W3C does not count that as accessible unless there is another way [1] | On a student's own PC: copy the code and open GitHub there. On a shared PC the phone stays the safe way; the QR picture removes the typing of the address | S-11, W-06 |
| **2.5.8** Target size (AA) | Check boxes are 13 pixels and menu links 23 high. They pass only because of the space around them | Buttons 40 and 36 high, small ones 28, the whole row for a check box | F-05, F-06 |
| **2.4.2** Page titled (A) | Always "Gitbox", also with two projects open | State and project in the title | W-09 |
| **4.1.3** Status messages (AA) | Results are announced. That Gitbox has stopped is not | The band is an alert; a new headline is a polite message | F-03, W-03 |
| **2.4.11** Focus not obscured (AA) | Passes; nothing is fixed to the window | It stays so. Only the column of facts remains in view in a wide window, beside the list and never over it. A fixed message box was considered and rejected for this reason [2] | W-03 |
| **2.4.1** Bypass blocks (A) | Passes through headings and landmarks. Without a screen reader there are two stops for each file before the message box | "Skip to the next step"; one stop for a list | W-05, W-09 |

### Met, and to be kept

| Criterion | Evidence |
|---|---|
| 1.3.1 Structure, 2.4.6 Headings and labels | One `h1`, headings in order, labels on every field, landmarks for header, navigation and main |
| 1.4.1 Use of colour | States also in words. The one-letter codes have full words for screen readers, but only a tooltip for everybody else (UX-19) |
| 1.4.3 Text contrast | Lowest value 4.91 to 1 |
| 1.4.4 Resize text, 1.4.10 Reflow | 200 % text and 320 pixels without sideways scrolling |
| 2.1.1 Keyboard, 2.1.2 No trap | Every control reached and left with Tab |
| 2.3.1, 2.5.1, 2.5.4, 2.5.7 | Nothing flashes; no gestures, movement or dragging |
| 3.1.1 Language | `lang="en"` |
| 3.2.3, 3.2.4 Consistency | The same navigation everywhere. One exception: "Save checkpoint" first opens the review and then saves |
| 3.3.1 to 3.3.4 Errors | Named in words with a suggestion; changes are reviewed and can be undone |
| 4.1.2 Name, role, value | Native controls |

**3.2.6 Consistent help (A)** has nothing to check today, because the page has no help. Once there is a Help entry, it stands at the same place in every view.

**Not checked:** 1.4.12 text spacing, a real screen reader, and Windows' own contrast themes.

**Outside our control:** GitHub's page on the phone, Visual Studio, and the Windows console. The console is one more reason to leave it (S-01, S-07).

### Windows' contrast themes

![Today's page in emulated high contrast](img/17-high-contrast.png)

*Today, emulated. At 14 of 16 stops of the Tab key the page looks exactly like this: nothing shows where the keyboard is. The focus is drawn as a shadow, and high contrast removes shadows.*

The new parts follow four rules, found by trying the mock-ups in the same setting:

1. Nothing that matters is drawn as a shadow. Focus is an outline, edges are borders.
2. What is chosen has a border, although only a contrast theme shows it. A tinted ground alone disappears.
3. Signs take the colour of the text (`CanvasText`). Brown and green vanished on some grounds.
4. The QR picture keeps its own colours (`forced-color-adjust: none`), or a phone cannot read it.

The message box shows the focus around the whole box, not only around the line of text.

## 4. Approachable for people with little computer experience

W3C's guidance for people with cognitive and learning disabilities has eight objectives [3]. It is no part of the AA level, but it describes our first user well.

| Objective | In Gitbox today | With this plan |
|---|---|---|
| Understand what things are and how to use them | "main", "as last fetched", "Inspector" | Plain names; "What is a checkpoint?" beside the button |
| Find what is needed | Save is off the screen | One main button at the top |
| Clear content | Long sentences, Git's words | At most 20 words, one idea each |
| Avoid mistakes, and correct them | Careful, but asks before harmless steps, and the way back is hidden | Undo beside the result; questions only when something is lost |
| Focus | Code fills the screen; a clock counts seconds | Facts first, code on request, minutes |
| No reliance on memory | An address to type, codes to tell apart, commands named in texts | QR picture, choosing instead of typing, one code at a time |
| Help and support | A guide outside the program | Help in the header, a report to copy |
| Adapt to the person | An experience level asked too early | Starts simple; more detail in Details, remembered for the GitHub account |

### Rules that follow

1. **Nobody has to know a word to go on.** If a sentence contains an unfamiliar word, the button beside it still says what to do.
2. **Nobody has to remember.** What was typed, chosen or done is on the screen. Names are chosen from lists.
3. **Nobody is hurried.** Limits that must exist, such as GitHub's 15 minutes for a code, are shown in minutes and end in "Get a new code".
4. **Nobody is blamed.** The page says what is, not what the student did wrong.
5. **Nothing depends on a skill of the hand.** No double click, no right click, no dragging, no hover.
6. **A wrong click costs one click.** Everything that can be undone can be undone on the spot.
7. **The page keeps still.** Rows do not jump while somebody reads or points. New files are added at their place in the list, and a button does not change under the pointer.

### The limit on being signed in

Gitbox signs out of GitHub after 15 minutes without keyboard or mouse on the whole PC. On a shared PC this protects the student, and nothing is lost: the work stays, and the last backup is made first. It stays, with three additions: the page says that it happened and why, "Connect again" is one press, and what was typed is still there. Any movement of the mouse or any key extends the time, in every program.

The same three hold when she finished on another PC. GitHub then ends all of her Gitbox connections at once (D-084 f), and a page that simply stopped backing up would be the worst answer.

## 5. Working with a screen reader

| Moment | What is said | How |
|---|---|---|
| A view opens | Its headline | Focus on the heading |
| The state changes | The new headline, once, when the user pauses | One polite region for the whole page |
| A file is saved in Visual Studio | Nothing, unless the headline changes | Counts change silently |
| Saving, sharing | "Saving", then the result | The same region |
| A refusal | All three parts, then the button | Focus on the message |
| Gitbox is closed | At once | `role="alert"` |
| Before and now | "Events.aspx, line 14. Before: … Now: …" | Text, not colour |
| The GitHub code | The code letter by letter, and its time on request | Text with spaces between the letters for the voice; the remaining time is not announced |

## 6. How it is checked

Three layers, from the cheap and constant to the rare and valuable. No new dependency is needed.

**With every change, by the computer**

- `assets_test.go` and `theme_test.go`: colours, tokens, contrast of every ink on every surface. To be added: the dark values, control edges at 3 to 1, and no `outline: none`.
- `pagecheck.mjs`: names, roles, headings, contrast of painted text. To be added: the list of forbidden words, the focus after an update, one main button per view.
- **New, F-09:** a small check in a real browser. It opens the page at 360, 768, 1280×800 and 1440, in both themes, and fails if the main button is out of the first screen, if the page scrolls sideways, if a stop shows no focus in high contrast, or if typing is interrupted. These are exactly the defects that the present tests cannot see.

**With every new view, by hand, about ten minutes**

1. Unplug the mouse and do the main task.
2. Set the text to 200 %, then the window to 320 pixels.
3. Look at it in the light and the dark theme, then in a Windows contrast theme, once dark and once light.
4. Do the main task with Narrator, which is part of Windows, with the screen covered.
5. Turn off animations in Windows.
6. Read every sentence aloud. If one needs a second reading, shorten it.

**With people**

- The rehearsal and the pilot in [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md) measure understanding.
- Before a public release: at least one person who works with a screen reader, one who uses the keyboard only, and one with low vision, each with the same tasks.

## 7. Order

| By when | What |
|---|---|
| **Phase 1** | The four requirements that fail, focus in high contrast, sizes, the contrast of both themes |
| **Phase 2** | Status block with its announcements, one stop for a list, titles, plain words |
| **Before the pilot** | The ten-minute check on every view a student meets, Narrator included |
| **Before a public release** | Sessions with people with disabilities; a published statement of what is met and what is not |

## Sources

Read on 24 December 2026.

1. W3C, [Understanding 3.3.8 Accessible Authentication (Minimum)](https://www.w3.org/WAI/WCAG22/Understanding/accessible-authentication-minimum.html)
2. W3C, [Understanding 2.4.11 Focus Not Obscured (Minimum)](https://www.w3.org/WAI/WCAG22/Understanding/focus-not-obscured-minimum.html)
3. W3C, [Making Content Usable for People with Cognitive and Learning Disabilities](https://www.w3.org/TR/coga-usable/), Working Group Note, 2021
4. W3C, Understanding [2.2.1 Timing Adjustable](https://www.w3.org/WAI/WCAG22/Understanding/timing-adjustable.html), [3.3.7 Redundant Entry](https://www.w3.org/WAI/WCAG22/Understanding/redundant-entry.html), [2.5.8 Target Size (Minimum)](https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum.html), [1.4.11 Non-text Contrast](https://www.w3.org/WAI/WCAG22/Understanding/non-text-contrast.html), [3.2.6 Consistent Help](https://www.w3.org/WAI/WCAG22/Understanding/consistent-help.html) and [2.4.1 Bypass Blocks](https://www.w3.org/WAI/WCAG22/Understanding/bypass-blocks.html)

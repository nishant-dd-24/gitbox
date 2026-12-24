# Product and UX strategy

What Gitbox should be for a student, the rules that follow from it, the words it uses, and what other products teach.

## 1. The idea

> **Gitbox answers two questions beside Visual Studio: where is my work, and what do I do next? Git stays out of sight.**

Today Gitbox is a careful Git client that explains its operations. A student does not think in operations. They think: *I have made the registration page. Is it safe? Does Rohan have it? Can I go home?* The strategy is to turn the same engine around, so that it answers these.

| | Asha's first ten minutes today | With this plan |
|---|---|---|
| Opens Gitbox | A black window asks for `OWNER/REPO` | A page: "Connect GitHub to get your project" |
| Gets the project | Types an address and a folder | Chooses CampusEvents from her list |
| Starts to work | Reads "No changes since the last checkpoint" | Presses "Open in Visual Studio" |
| Comes back | Raw diff text, and the save button far below | "You changed 3 files" with one box and one button |
| Is unsure | Asks the student beside her | Reads "Backed up at 13:23. Not shared with the team yet" |

## 2. Who it is for

**First: a student in a web development course.** Uses Visual Studio on a shared lab PC with one Windows account, has a phone and a GitHub account, works in a team of two to four, and may never have used Git. This is Managed Mode on Windows (D-086). The first three users are students in their WAD lectures.

| Who else | What they need from this plan |
|---|---|
| Teammates who use another Git client | Ordinary commits with readable messages |
| The teacher | Work that arrives on GitHub, and no questions about the tool |
| Whoever looks after the lab PCs | One installation, nothing left behind by students |
| Developers on Linux (Isolated and Trusted Mode) | That nothing they use gets worse |

**Four jobs decide everything else:**

1. When a part of my work runs, I want to **keep it**, so that I can go on without fear.
2. When I leave the lab, I want my work to be **safe and my account closed**, so that I can go on at any PC.
3. When we work as a team, I want to **give them my part and get theirs**, so that there is one project.
4. When I have broken something, I want to **go back**, so that I lose minutes and not days.

**Gitbox is not** a Git course, a code editor, a replacement for GitHub's website, or a chat. If a feature serves none of the four jobs, it does not go on a student's page.

## 3. Principles

Each has a rule that can be checked. The other documents refer to them as P1 to P8.

| | Principle | On the screen | Check |
|---|---|---|---|
| **P1** | **The work first, Git never required** | Pages, files, people and times. Git's words live in Details only | A word test in the page's own tests (section 5) |
| **P2** | **One place, one next step** | One status block at the top of Work, with one main button | Cover the rest of the page: is it still clear what to do? |
| **P3** | **Every action answers five questions** | What will happen, why, does it touch my files, what if it goes wrong, how do I get back (section 4) | The table in section 4 is complete for each new action |
| **P4** | **Safe by design, so few questions** | Undo rather than "Are you sure?". A question only when something is lost, others see it, or a real choice exists | Count the questions in the everyday path: it should be none |
| **P5** | **Nobody has to explain it** | The next section | The stranger test |
| **P6** | **The truth about safety** | "Backed up at 13:23", never just "Safe". What is not known is said to be not known | No safety statement without its time, and none that outlives its truth |
| **P7** | **Calm and quick** | Reacts at once, works in the background, moves nothing without a reason | Answers within 0.1 s; anything over 1 s shows progress |
| **P8** | **Details one step away, never in the way** | "What does this do in Git?", Details, and the experience choice there | A curious student or a teacher finds them; nobody needs them |

### P5, in full: self-discovery without help

This is a requirement of the product, not an extra. For every workflow the question is:

> If I give this application to a student who has never used Git and provide no verbal instructions, can they figure out what to do?

| Asked for | How Gitbox meets it |
|---|---|
| Guidance when it is needed | The status block says one next step, chosen from the real state |
| Explanations of unfamiliar ideas | "What is a checkpoint?" opens two sentences in place. Only four ideas need this: checkpoint, backed up, share, combine |
| Guided first-time workflows | The first project is the guide: connect, choose, open in Visual Studio, save, share. Each step is the real thing, not a sample |
| Actions found without a manual | A named button beside the thing it acts on. No icon without a word, nothing behind a right click |
| Empty places that help | Every empty view says what belongs there and has a button for it |
| Clear status | Four facts in words: Saved, Backed up, Uploaded, New from the team |
| Recovery instructions | Every refusal ends in a button. Every undo has its own way back beside it |
| Consistent patterns | One form for all statuses, results and refusals: what happened, is it safe, what next |
| No accidental damage | A copy before every change, nothing forced, a red button only where something is lost |
| Learning by doing | A hint comes once, when its situation first arises, and goes when the step is done |

**Limits, so that the application does not become a tutorial:**

- At most one hint is in view, and it is one or two sentences.
- No tour, no video, no progress badges, nothing that must be clicked away before work can begin.
- A hint never says what the screen could make obvious. If a hint is needed twice, the screen is wrong.

**Five situations that must not occur**, and what prevents each:

| A student has to… | Prevented by |
|---|---|
| ask the teacher what a button does | Verb and object on each button, and its effect in one line beside it |
| search the web for an error | Errors in the student's words, with the way out as a button |
| read Git's documentation | None of its words on the page |
| ask an experienced student for a rescue | Undo and "Bring them back" where the mistake was made |
| memorise commands or steps | The next step is on the screen in every state |

**The stranger test** is part of "done" for each task in the roadmap that changes a screen: somebody who has not seen it, and has not used Git, completes the task while nobody speaks.

## 4. What each action must say

One line before the button, the rest one click away, the way back in the result.

| Action | What happens | Why do it | My files? | If it goes wrong | Way back |
|---|---|---|---|---|---|
| **Save checkpoint** | Keeps the project as it is now | You can come back to it, and it is what you upload | Not touched | Nothing is saved, and your message stays in the box | Undo the last checkpoint ¹ |
| **Upload** | Puts your checkpoints into the project on GitHub | Your team and your teacher can see and use them | Touched only if a teammate was faster: their work comes in first | Nothing is sent; try again later | What was uploaded stays visible; an undo is a new checkpoint ¹ |
| **Get latest** | Brings in what the team has uploaded | You work on the newest version | Yes: files the others changed. Never over changes of yours | It stops and changes nothing | Undo this ¹ |
| **Combine** | Puts your work and a teammate's together | Both of you have new work | Yes | Where both changed the same lines, you choose | "Go back to before combining" |
| **Undo changes** | Puts chosen files back as they were at the last checkpoint | A try did not work | Yes, only those you chose | Nothing changes | "Bring them back" ¹, kept for at least 30 days |
| **Finish and sign out** | Makes a last backup, signs out of GitHub, closes Gitbox | The next person at this PC is somebody else | Not touched | It says what is only on this PC, before anything closes | Open Gitbox again, here or at another PC |

¹ New on the page. The engine can do most of it today; see [REPOSITORY_AUDIT.md](REPOSITORY_AUDIT.md) section 7 and the roadmap.

## 5. Words

Go writes every sentence, so a word is changed once for all interfaces. The table is for the beginner level. Linux modes and other levels keep their words.

| Git, or Gitbox today | A student reads | Why this word |
|---|---|---|
| commit, "Save checkpoint" | **Save checkpoint** (kept) | "Save" alone is Ctrl+S in Visual Studio. A checkpoint is known from games: a place you can return to |
| push, "Upload" | **Upload** (kept, "Upload 2 checkpoints") | Students know it from Google Drive, where they put work to keep it; "Share" needs an idea of teamwork that most do not have yet (decided 24 Dec 2026). The word alone does not tell it from the backup, so the sentence beside it does: *backed up* means safe, *uploaded* means that team and teacher see it |
| fetch | **Check for updates** | Known from every phone |
| pull, "Get latest" | **Get latest** (kept) | Says what you receive |
| merge | **Combine** (kept) | Says what happens to the work |
| conflict, "Settle" | **Choose what to keep** | Says what the student does |
| branch, "work area" | **Work area** (kept), only once it can be used on the page | Nothing to learn before it is needed |
| discard, "Undo changes" | **Undo changes** (kept) | |
| restore a snapshot | **Bring back** | The counterpart of undo |
| recovery snapshot | **Copy** ("the copy from 13:05, before you undid 2 files") | "Snapshot" is one more word for the same idea |
| commit message | **What did you do?** | A question people can answer |
| device sign-in | **Connect GitHub** | What it is for. "Sign in" makes people look for a password box |
| End session | **Finish and sign out** | What a student wants when leaving |
| Workbench, Activity, Inspector | **Work, History, Details** | Plain nouns |
| repository | **Project** | |
| author, "GitHub" in a clash | **The person's name** | A team has names |

**Never on a student's page:** main as a headline, `origin/`, HEAD, staged, tracked, untracked, diff, hunk, revert, reset, amend, commit ids, "terminal", names of Gitbox commands. They may appear in Details.

**If nobody else has ever added anything to the project,** the page says "GitHub" where it would say "the team".

Two words carry the most risk and are tested first with students: **checkpoint** and **share**. If fewer than two of three can say in their own words what each does, the word changes, not the student. The test is in [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md).

## 6. The picture in the student's mind

```mermaid
flowchart LR
  V["Visual Studio<br/>you type and save"] --> P["This PC<br/>your files"]
  P -->|"Save checkpoint<br/>you decide when"| K["Checkpoints<br/>places to come back to"]
  P -.->|"by itself,<br/>while connected"| B["Backed up<br/>safe on GitHub, apart<br/>from the team's version"]
  K -->|"Upload<br/>you decide when"| T["The project on GitHub<br/>your team and teacher<br/>see and use it"]
  T -->|"Get latest"| P
```

Three facts carry all of it: **Saved** (a checkpoint), **Backed up** (safe), **Uploaded** (the others have it). One honest limit belongs to it: everybody with access to the project can find the backup on GitHub. Gitbox says so once, at the moment of connecting.

## 7. What "SaaS-grade" means here

Two halves that carry each other: it behaves like the best everyday products, and it is made with their care.

### Behaviour

| Quality | In Gitbox |
|---|---|
| You always know the state | The status block, in words, with times |
| It reacts at once | Buttons answer within 0.1 s; a save took 0.5 s in the test |
| It works in the background | Backup and the check for new work, without a dialog |
| Mistakes are cheap | Undo beside the result |
| It is the same everywhere | One set of parts, one form of sentence |
| It gets out of the way | One screen for the day, made for visits of a few seconds |

### Craft: quiet confidence

The visual direction is premium, minimal and restrained. Quality shows in precision: typography, spacing, edges that line up, an answer to every press. Not in effects.

| Asked for | How Gitbox meets it |
|---|---|
| Strong typography, controlled hierarchy | One family, five sizes for language, each with one job. The status sentence is by far the largest thing on the page |
| Generous but purposeful spacing | Eight distances. Each says what belongs together |
| A restrained palette | Neutrals almost without colour, one blue, three state colours that appear only with a word |
| Consistent geometry | Three control heights, two corners |
| Subtle borders and shadows | Hairlines between parts. One raised thing per view |
| Polished small movements | A short list, each an answer to something the student did |
| Excellent light and dark themes | Designed as a pair, both checked for every ink on every ground |
| A desktop application, not a developer's utility | A window of its own with an icon, no console, no monospaced decoration |

**The ultimate test has two people in it.** A first-semester student should feel at ease when Gitbox opens, and an experienced developer should find it credible. They do not pull in different directions: both dislike clutter, both trust exact words and clean edges. Where they do differ, the student decides and the developer finds more in Details. Section 12 makes it measurable.

**Left out on purpose:** gradients, glass, dashboards, scores and streaks, avatars and decoration, badges, a sales page inside the tool, and anything that imitates a terminal. A student looks at Visual Studio nearly all the time. Gitbox is the instrument beside it.

Values, parts and pictures are in [DESIGN_SYSTEM.md](DESIGN_SYSTEM.md).

## 8. What other products teach

### Git clients

| Product | Learn | Leave |
|---|---|---|
| **GitHub Desktop** | One button in one place changes with the state: fetch, pull, push with a count [1]. A first screen with a few large choices [2] | Fetch, pull and push must be understood. In a conflict it sends people to an editor or the command line [1]. A practice repository as the recommended start [2]: our student has a real project |
| **Visual Studio's own Git window** | It is where the code is | Git's words throughout [3]. It is also our neighbour on the screen, so Gitbox must say once that students do not need it |
| **Anchorpoint** (for artists) | Plain verbs for people who do not program; one timeline [4] | "Sync" that saves, gets and shares in one press [4]. In a student team this shares half-finished work that does not build |
| **GitButler, Tower, GitKraken** | Undo is a feature of the whole program [5][6][7] | Built for people who know Git well |
| **Gitless** (research) | People were more content when the *ideas* were made simpler, not only the names [8] | The study had 11 people and found no large gain in speed. We take the direction, not a promise |

### Everyday products

| Product | Learn | Leave |
|---|---|---|
| **Google Docs** | "Saving…" and "Saved to Drive" stand beside the title, in words [9] | Work that others see at once. In code, sharing is a decision |
| **OneDrive** | The idea of a state for each place | State shown by symbols alone; Microsoft needs a page to explain them [10] |
| **Figma** | Going back keeps the newer versions too. A clash is a choice between two, side by side [11][12] | Checkpoints made by themselves: a checkpoint here is also a message to the team |
| **Linear** | Discipline: a theme from few values, less colour in the neutrals, stronger text, exact alignment [19]. Everything can be reached from the keyboard, and the shortcuts can be looked up [13] | A command menu for beginners. They cannot search for a word they do not know |
| **Raycast** | The feel of a desktop tool: it answers at once, the action and its key stand together at the bottom of the window, signs follow one rule of line [20] | Typing as the way to find things |
| **Notion** (from use) | An empty place invites the first step. More appears when it is asked for | A blank page as the start: our student wants to be led |
| **WhatsApp Web** (we assume that most students know it) | Connect a computer with the phone; the computer never sees a password | |

### Studies and guidance

- Of 579 students in a course that required GitHub, most used only a few features and worked together little [14]. *So: few actions, done well.*
- For new teams, version control and combining were the largest difficulty. Some also uploaded their code elsewhere because they did not trust their use of Git [15]. *So: "is it safe?" comes before any feature.*
- Tutorials before use interrupt, are forgotten, and do not reliably help. Help should come with the situation [16]. *So: P5.*
- An empty view should say what the state is, teach in place, and lead into the task [17].
- Confirmations belong to serious or final steps. Used often, people click through them [18]. *So: P4.*

## 9. What must not change

The transformation is one of surface and order. These stay:

1. No file is changed, moved or deleted without a copy first.
2. Nobody's work on GitHub is ever overwritten from the page.
3. The page never says that work is safe when Gitbox does not know it.
4. No checkpoint is made and nothing is shared without the student's click. The backup is the one exception, and it is explained at the moment of connecting.
5. The GitHub password is never typed on the PC. The connection ends when the student leaves.
6. A project leaves a PC only when GitHub has all of it.
7. Fewer questions never means fewer protections. The experience choice changes words, not safety (D-024).
8. One program, no installation of parts, no build step for the page, no request to any other site.

## 10. Now, next, later

| | What | Why now, or why not |
|---|---|---|
| **Now** | The twelve defects: save in view, typing not interrupted, the notice when Gitbox stops, changes and new files always shown, honest words after an undo, the warning before ending | Small, local, and each can cost trust or work |
| **Now** | Readable size, visible edges and focus, the word list, the new brief and both themes as tokens | Everything later is built on them |
| **Next** | One workspace: status block, one-step save, files grouped as pages, results with a next step, in the light and the dark theme | The heart of the product |
| **Next** | A start on the page: connect, choose, open in Visual Studio. Then a window of its own with an icon | Without it no student gets to the heart alone |
| **Next** | The team: who shared what, share in one flow, bring back in place, history | Students work in teams, and mistakes are daily |
| | **The pilot with three students** | |
| **Later** | Work areas on the page, undo of any step, bringing in an existing folder, a start without a console, other languages | Useful, but nobody is stopped without them in the first weeks |

Tasks, order and acceptance are in [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md).

## 11. Assumptions that were questioned

| Assumption | Finding |
|---|---|
| "It mainly needs a modern look" | The five worst findings are about behaviour and trust, and a new look on top would hide them. The look matters too: something that looks neglected is not trusted with a semester's work. So both are done together, view by view |
| "Beginner-friendly means playful" | The same students work in Visual Studio. Large plain sentences help them; a mascot and confetti only tell them that they are not taken seriously |
| "Beginners need fewer features" | They need the same safety with fewer questions and one next step |
| "More explanation helps" | Today's page explains a great deal: "Get latest" does it three times. Students read little. Say less, later, and beside the button |
| "Ask how experienced they are" | A beginner cannot answer that. Start simple and keep the rest within reach |
| "One Sync button is simplest" | Getting is harmless and sharing is not. Two verbs, put in the right order by Gitbox |
| "Save by itself, as Google Docs does" | The backup already does this. A checkpoint is a deliberate step with a message, and the teacher reads it |
| "Call it Save" | Visual Studio has a Save. Two meanings of one word in two windows side by side would be the worst choice |
| "An expert view is needed for the teacher" | GitHub's website is that view |

## 12. How we will know

The measure is the product owner's own sentence:

> A student should be able to sit down at a computer, open Gitbox, connect their account, start working, save their progress, and collaborate with classmates without requiring someone to walk them through every step.

It becomes numbers in [USABILITY_TEST_PLAN.md](USABILITY_TEST_PLAN.md). Three of them guide the work before that:

- Workflows a first-time user can finish alone: **1 of 16 today, 14 of 16 for the pilot** ([UX_AUDIT.md](UX_AUDIT.md), section 5).
- Reviews to click through in the everyday path (save, get, share, finish): **4 today, none** when nothing is lost and nothing has to be decided.
- Words and signs from Git on a beginner's page: **19 different ones today** (UX-18 to UX-20), **none**.

And for the look, two short forms in the same plan: three words a student chooses for the first screen, and an experienced developer's answer to "would you trust this with your work, and what looks unfinished?"

## Sources

Read on 24 December 2026. The makers' own pages describe their products as they see them.

1. GitHub Docs, [Syncing your branch in GitHub Desktop](https://docs.github.com/en/desktop/working-with-your-remote-repository-on-github-or-github-enterprise/syncing-your-branch-in-github-desktop)
2. GitHub Docs, [Creating your first repository using GitHub Desktop](https://docs.github.com/en/desktop/overview/creating-your-first-repository-using-github-desktop)
3. Microsoft Learn, [Git fetch, pull, push and sync in Visual Studio](https://learn.microsoft.com/en-us/visualstudio/version-control/git-fetch-pull-sync?view=vs-2022)
4. Anchorpoint, [Git settings and commands](https://docs.anchorpoint.app/git/settings-and-commands/) and [First steps](https://docs.anchorpoint.app/docs/version-control/first-steps)
5. GitButler, [Operations history](https://docs.gitbutler.com/features/timeline)
6. Tower, [Undo](https://www.git-tower.com/features/undo)
7. GitKraken, [Comparison with Sourcetree](https://www.gitkraken.com/compare/gitkraken-vs-sourcetree) (undo and redo)
8. Perez De Rosso and Jackson, [Purposes, Concepts, Misfits, and a Redesign of Git](https://dspace.mit.edu/handle/1721.1/106271), OOPSLA 2016
9. Google Docs Editors Community, [thread on the save status](https://support.google.com/docs/thread/377421504/)
10. Microsoft Support, [What do the OneDrive icons mean?](https://support.microsoft.com/en-us/onedrive/what-do-the-onedrive-icons-mean)
11. Figma Help, [View a file's version history](https://help.figma.com/hc/en-us/articles/360038006754-View-a-file-s-version-history)
12. Figma Help, [Get updates from main files](https://help.figma.com/hc/en-us/articles/5665728006423-Get-updates-from-main-files)
13. Linear changelog, [Contextual command menu](https://linear.app/changelog/2019-10-07-contextual-command-menu) and [Keyboard shortcuts help](https://linear.app/changelog/2021-03-25-keyboard-shortcuts-help)
14. Kapoor, Blanchard and Gardner-McCune, [Evaluating the impact of structured educational resources on Git/GitHub usage](https://peer.asee.org/evaluating-the-impact-of-structured-educational-resources-on-git-github-usage-in-an-introductory-programming-course.pdf), ASEE
15. [Study of novice agile teams](https://ar5iv.labs.arxiv.org/html/2107.04254), arXiv 2107.04254
16. Nielsen Norman Group, [Onboarding tutorials vs. contextual help](https://www.nngroup.com/articles/onboarding-tutorials/)
17. Nielsen Norman Group, [Designing empty states](https://www.nngroup.com/articles/empty-state-interface-design/)
18. Nielsen Norman Group, [Confirmation dialogs can prevent user errors](https://www.nngroup.com/articles/confirmation-dialog/)
19. Linear, [How we redesigned the Linear UI](https://linear.app/now/how-we-redesigned-the-linear-ui)
20. Raycast, [A fresh look and feel](https://www.raycast.com/blog/a-fresh-look-and-feel)

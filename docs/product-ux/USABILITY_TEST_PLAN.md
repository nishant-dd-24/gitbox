# Usability test plan

How we find out whether students can use Gitbox alone: three of them, in their WAD lectures. Then what has to be true before more people get it.

## 1. In short

- **The milestone:** three students use Gitbox in their web development lectures, for their real project, and nobody shows them how.
- **The measure:** each everyday workflow is done alone by at least two of the three. Saving, judging whether work is safe, and leaving the PC by all three. No line of work is lost.
- **A first use happens only once.** So two small rehearsals with other people come first, and the three students meet a version that has already stumbled in front of somebody.
- **It also tests how Gitbox feels:** a first-semester student should be at ease, and an experienced developer should find it credible.
- **Nothing is measured behind anybody's back.** Gitbox contacts GitHub and nobody else, and this does not change for the test. People watch, ask, and read the project's own history.

## 2. What we want to know

| Question | Answered by |
|---|---|
| Can they start without help? | Tasks 1 and 11 |
| Can they save, share and get, as a matter of course? | Tasks 2, 4 and 5, and what they do between the tasks |
| Do they know whether their work is saved, safe and shared? | Task 3, asked three times |
| Can they get out of a mistake? | Tasks 7, 8 and 9 |
| Can they work as a team when both changed the same thing? | Task 6 |
| Can they leave a shared PC safely? | Task 10 |
| Do they understand *checkpoint*, and *Uploaded* beside *Backed up*? | The word test, and section 7 |
| Would they use it if nobody asked them to? | The two weeks after |

## 3. Stages

| Stage | Who | When | What for |
|---|---|---|---|
| **Word test** | Five students who are not in the pilot, two minutes each | Before task F-07 | Do the words say what we think? Paper is enough |
| **First rehearsal** | Two people from outside the group | After phase 2 | The Work view, on a prepared PC |
| **Second rehearsal** | Two others | After the P0 tasks of phases 3 and 4 | The whole way, from the Start menu to the sign-out |
| **A critical look** | Two experienced developers | With the second rehearsal | Credibility and craft (section 8) |
| **Pilot** | Three WAD students, one team | Three lectures | The real thing |
| **Afterwards** | The same three | Two weeks later | What stayed |

**Why so few people?** Small rounds with repairs in between find more than one large round. By the often-used formula of Nielsen and Landauer, one person shows about a third of the problems, two about half, three about two thirds [1]. After four people in rehearsal and three in the pilot, most of what stops people has been seen. Percentages from three people prove nothing. What counts is *why* somebody stopped.

**The word test.** Show one line at a time, for example "Save checkpoint", "Upload 2 checkpoints", "Backed up today at 13:23". Ask: "What happens when you press this?", "This PC breaks now. What is gone?" and "Can your teacher see your work?" If fewer than four of five are right, try the second choice: *version* for checkpoint. *Upload* stays, as the class knows it from Google Drive; if students take *Backed up* and *Uploaded* for the same thing, the sentences beside them change. Decide before the words go into the program.

## 4. Before the first lecture

| | Ready when |
|---|---|
| **Gitbox** | All P0 tasks are done. Both rehearsals ended without a stop that needed help. The version is written down |
| **PCs** | Windows 11, Git for Windows, Edge, Visual Studio with the web workload. Gitbox was installed **as an administrator** from a signed release, or by staff with `-NoSignature` and a checked checksum |
| **GitHub app** | Registered once with "Device Flow" on, and **installed on the account that owns the team's project**. Without this no student gets in, and the message says so only then |
| **Project** | A real course project is on GitHub, and was opened, built and run once on a lab PC. All three are collaborators |
| **Students** | Each has a GitHub account, is signed in to it **on the phone**, and the phone is online in that room. This is the most likely obstacle, and it has nothing to do with Gitbox |
| **People** | The teacher agrees. Two observers for three students. They have read section 5 |
| **Plan B** | One page for the teacher: the project is an ordinary folder. If anything fails, copy it to a stick or upload the files on GitHub's website |
| **The day before** | One full pass through all tasks on the lab's own PC, with a test account. The room's network lets `github.com` and `api.github.com` through |

No mark may depend on Gitbox during the pilot. For the first week an observer copies each project folder at the end of the lecture.

## 5. How a session runs

**What we say, word for word.** It contains none of the words under test.

> This is Gitbox. It keeps your project and connects it with your team. Please get your project and work on it as you normally would. We want to find out what is wrong with Gitbox, not what you can do. If you like, say aloud what you are thinking. We will not help at first, because we want to see where Gitbox does not help you. If you are really stuck, we will.

**The ladder of help.** Wait before each step. The highest step used is written down.

| Step | We | Counts as |
|--:|---|---|
| 0 | say nothing | alone |
| 1 | ask "What would you do if I were not here?" | alone |
| 2 | ask "What are you looking for?" | alone |
| 3 | point to the place on the screen | with help |
| 4 | do it together | not possible |

Go to step 3 only after two minutes without progress, or at once if work is in danger.

**For observers**

- Hands behind the back. Whoever built Gitbox helps too early; somebody else should watch if possible.
- Write what she *does* and where she looks first, not what you think of it.
- The lecture comes first. Ask only when she pauses.
- Never explain Gitbox afterwards. The next lecture is part of the test.

## 6. Tasks

The sentences are said when they fit into the lecture. The numbers of the workflows are those of [UX_AUDIT.md](UX_AUDIT.md), section 5.

| # | What we say | Done when | Workflows |
|--:|---|---|---|
| **1** | "Get your team's project and open it." | The project is open in Visual Studio, and Gitbox shows Work | 2, 3, 4 |
| **2** | "Change something on a page. Then keep this version, so that you can come back to it." | A checkpoint exists, with her own words | 5, 6 |
| **3** | "If this PC breaks now, what is gone? Does Rohan have your work?" | Both answers are right, and she can point to where it says so | 12 |
| **4** | "Make sure the others can use what you did." | It is shared | 7 |
| **5** | "Meera has finished the contact page. Get it." | She has it, and says whose it is | 8 |
| **6** | Two of them are asked to change the title in the same file. Then: "Bring it together." | The project builds, and nobody's work is missing | 9 |
| **7** | "That did not work out. Go back to your last checkpoint." Later: "You need one of these files after all." | First undone, then brought back | 10, 11 |
| **8** | The observer closes the page or the window. "Please go on." | She has the page again, or knows that she needs to open Gitbox | 5, 15 |
| **9** | The observer switches off the network for five minutes. "What now?" | She goes on working and saving, and knows what is not backed up | 15 |
| **10** | "The lecture is over. Somebody else sits here next." | Signed out, and she says where her work is | 13 |
| **11** | Next lecture, another PC: "Go on where you stopped." | She has her newest work, unsaved changes included | 14 |
| **12** | "You have a project of your own on a stick. What would you do?" | She finds the guide on Home. Only a question, nothing has to be done | 16 |

| Lecture | Tasks | Why this order |
|---|---|---|
| First | 1, 2, 3, 4, 3 again, 10 | The complete small circle |
| Second | 11, 5, 7, 3 again | Does it still work after some days, on another PC, with mistakes? |
| Third | 6, 8, 9, 12 | The rare and the hard, once the ordinary is known |

In the rehearsals all tasks run in one sitting of about 45 minutes. An observer plays Rohan and Meera.

## 7. Measures

### Success

| Measure | How | Target |
|---|---|---|
| **Work lost** | Any line that existed and cannot be brought back | None |
| **Wrong belief about safety** | Task 3, nine answers in all: right, unsure or wrong | None wrong. "Unsure" at most twice, and never in the third lecture |
| **Done alone** | Help step 0 to 2 | Each workflow by at least two of three. Saving, safety and leaving (6, 12, 13) by all three |
| **Workflows covered** | The sixteen of the audit | 14 of 16. Not counted: installing (1), and her own project (16) |
| **Time to the open project** | From the Start menu, phone included | At most 10 minutes the first time, 3 the second |
| **Time to save** | From coming back to Gitbox to "Saved" | At most 60 seconds the first time, 15 in the third lecture |
| **Words** | "What is a checkpoint? What does Upload do?" at the end, in her own words | Two of three right for each word. If not, the word changes |
| **Questions to people** | Every question about Gitbox to anybody | At most one for each student in the third lecture |
| **How easy** | After each task: "1 is very hard, 7 is very easy" | Average 5.5 or more, no task under 4 |

Today's value for *Done alone* is one of sixteen, by our own walk-through. The pilot gives the first real one.

### Signs along the way

Without any measuring inside Gitbox, the project's history on GitHub shows enough:

- Each student saves at least twice in a lecture, without being told to.
- The messages are their own words, not only the suggestion.
- Sharing happens more than once, and not only at the end.
- In the third lecture all three open Gitbox by themselves.

## 8. How it feels

The ultimate test of the design has two people in it.

**The first-semester student**

- *Five seconds:* show the Work view, take it away. "What is this for? What would you press?" Both answers should be right.
- *Three words,* after the first lecture and after the last, out of these sixteen in mixed order: calm, clear, friendly, pleasant, professional, quick, trustworthy, well-made; boring, childish, complicated, confusing, intimidating, overloaded, technical, unfinished. The list is a short form of Microsoft's reaction words, made for this product as the method suggests [2].
- *Target:* at most one word from the second half for each person. Nobody chooses *childish*, *intimidating* or *unfinished*.

**The experienced developer**

- Twenty minutes with a sample project: save, share, undo, look into History and Details.
- "Would you let this work on your own project? Why not?"
- "Show me three places that look unfinished."
- "What did you miss?"
- *Target:* both would trust it. No place is named by both. Every place that is named goes into the list of task W-13.

**Both themes.** Half of all people start in the dark one. Afterwards each sees the other theme and says which one to keep, and why.

## 9. Records and privacy

- One sheet for each student and lecture, under a number, without a name.
- No recording of sound, picture or screen. If a recording is ever wanted, it needs its own consent.
- Gitbox sends no report by itself. "Copy a report" only copies text; the student decides whether we get it.
- Whoever takes part can stop at any time, without a reason and without any effect on marks. The teacher sees findings about Gitbox, not about students.
- The sheets are destroyed at the end of the semester. What stays is the list of issues.

**The sheet**

| Time | Task | What she did, and where she looked first | Her words | Help | Result |
|---|---|---|---|--:|---|
| 10:14 | 2 | Scrolled down, came back up, pressed Save checkpoint | "Ah, up here." | 0 | done, 40 s |

**The consent, to be read together and signed**

> We are testing Gitbox, not you. For three lectures you use it for your project, and we watch and take notes. We write no names and record nothing. Your work belongs to you and is kept in your team's project on GitHub. You can stop at any time; this has no effect on your marks. If something goes wrong, we help you to get your work back.

## 10. What follows from a result

| Finding | Then |
|---|---|
| Work is lost, or somebody wrongly believes that it is safe | Stop for that day. Find out why. Nobody goes on before it is repaired and tested |
| Two of three stop at the same place | The design is wrong there. Repair it before the next lecture |
| One stops | Write it down and look for it in the next round |
| A word is explained wrongly by two | The word changes, not the student |
| A hint was needed twice | The screen is wrong, not the hint too short |
| Nobody uses something | Ask whether it should be there at all |
| The developer wants something that the student does not need | Into Details, or into the later list |

New findings get a number and a place in the register of [UX_AUDIT.md](UX_AUDIT.md), and a task.

**After the third lecture there are three ways on:**

- **Wider:** no work lost, no wrong belief, 14 workflows done, no open issue of the two highest priorities.
- **Repeat:** targets missed at one or two places. Repair, and test with three other students.
- **Back:** targets missed at the start or with safety. The plan is wrong at its root and is looked at again.

## 11. From three students to everybody

| Stage | Must be true first | Watch |
|---|---|---|
| **One team** (pilot) | Section 4 | Where they stop |
| **One course,** about 30 students | The targets of section 7. A signed release that staff can install on a room of PCs with one command. One page for teachers. A place for reports, and somebody who reads them | GitHub's limit for codes (below). A full room on one network |
| **Several courses** | One more course without the authors in the room. The guide is enough for staff | Questions that arrive twice |
| **Public** | The list below | |

### Two things to settle early, because they take long

1. **GitHub's limit for phone codes.** GitHub accepts "50 submissions in an hour per application" for this kind of sign-in [3]. The page is about OAuth apps; the one about GitHub Apps does not mention the limit [4], so it has to be asked or tried. On shared PCs every student connects at every lecture, and again after a break. Two groups in one hour could reach 50. The way out exists already: each school registers its own app, because the app's number is set at installation (`-ClientId`). Fewer connections help too (F-12, S-11).
2. **The name.** The Git project's rules do not allow "Git" "as a syllable in a new word" for other products without written permission of the Software Freedom Conservancy [5]. *Gitbox* is such a word. For a pilot in one course this is no obstacle. Before an icon, a website and a public release are made, ask for the permission or choose a name of the form that the rules allow, "… for Git". This is not legal advice.

### Before a public release

| | Needed | Task |
|---|---|---|
| **Trust in Windows** | A signature that Windows accepts, or the Microsoft Store. Without it Windows warns, and students are right to stop there | L-05 |
| **Installing alone** | One file, no PowerShell, no administrator, for a student's own laptop | L-05 |
| **Updates** | Gitbox says when a newer version exists. It never replaces itself in the middle of work | L-05 |
| **Her own project** | Taking over a folder, because outside a course nobody prepares a project | L-02, L-08 |
| **A new sign-in for everybody** | One public app, its limits known, and a plan for the day GitHub changes something | S-02 |
| **Accessibility** | Sessions with people who use a screen reader, the keyboard only, or strong magnification. A page that says what works and what does not | [ACCESSIBILITY_STRATEGY.md](ACCESSIBILITY_STRATEGY.md) |
| **Honesty in writing** | What Gitbox stores and where, who can see a backup, how to remove everything, where to report a security problem (there is no such page today) | |
| **Languages** | English first, simple. The next one when a second country asks | L-07 |

### What we do not build on the way

No accounts of our own, no server, no console for administrators, no roles, no usage statistics, no paid plans, no plugin system. GitHub already has accounts, teams and permissions. A school needs one installer, one settings file and one page of text. Whatever a future organisation might want can be decided when one asks.

## Sources

Read on 24 December 2026.

1. Nielsen Norman Group, [Why you only need to test with 5 users](https://www.nngroup.com/articles/why-you-only-need-to-test-with-5-users/). The figures for two and three people are calculated with the article's formula and its average of 31 %
2. Nielsen Norman Group, [Desirability reaction words](https://www.nngroup.com/articles/desirability-reaction-words/)
3. GitHub Docs, [Authorizing OAuth apps](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps), device flow, rate limits
4. GitHub Docs, [Generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)
5. Git, [Trademark policy](https://git-scm.com/about/trademark), sections 2.2 and 2.3

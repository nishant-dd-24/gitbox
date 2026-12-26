# The first time, without a GitHub account

*Approved by Nishant on 26 Dec 2026. Steps 5 to 10 are built (27 Dec, D-089), but
not yet tried against github.com. Steps 1 to 4 are not built: "I'm new to GitHub",
`GitboxSetup.exe` and the download page.*

## Why

Most students in the class have no GitHub account. They have a project in a
folder on the PC. Gitbox today begins one step too late for them: it asks them
to sign in, and then to choose a project that is on GitHub already. Trying it on
26 Dec, Nishant got stuck too.

**Goal.** A student who has never heard of Git gets from a download link to
"Your project is on GitHub" without help and without a terminal.

**It has failed if** a student has to understand "repository", "client ID" or
"install an app"; if their original folder is changed; or if their GitHub sign-in
stays behind on a lab PC.

**Not part of it:** signing up on the student's behalf, taking over the history of
an existing `.git`, Git LFS, team projects, GitHub Classroom.

## What is fixed

- **The lab PCs have one Windows account, which everybody uses** (D-086). Gitbox
  cannot tell students apart until one signs in, so it never says "welcome back"
  and never assumes that a project on the PC belongs to whoever sits there.
- Files on the PC may not survive a restart.
- A sign-in is good for one project (D-088 c). GitHub shows Gitbox only projects
  for which the student has allowed the GitHub App.
- GitHub has to do the sign-up, with its own checks. Gitbox cannot see when it is
  finished.

## The whole flow

| | The student sees | The student does |
|---|---|---|
| 1 | Download page | Downloads and opens `GitboxSetup.exe`; "More info", "Run anyway" |
| 2 | Start menu | Opens Gitbox |
| 3 | "Do you have a GitHub account?" | **I'm new to GitHub** |
| 4 | "Create your account", with a picture to scan | Signs up on the phone, confirms the email address, then **My account is ready** |
| 5 | "Sign in with your phone", with a code | Types the code, **Authorize** |
| 6 | "Where is your project?" | **On this PC**, chooses the folder |
| 7 | "Make a place for it on GitHub", with a picture | Presses **Create repository** on the phone |
| 8 | "Let Gitbox use it", with a picture | Presses **Install** on the phone; once for each account |
| 9 | Progress | Nothing |
| 10 | "Your project is on GitHub" | **Open in Visual Studio** |

On a lab PC steps 1 and 2 are done already. Next time the student only does step
5, and chooses the project.

### 3 and 4: No account yet

```
Do you have a GitHub account?
GitHub keeps your project safe online, so a crash or a wiped PC cannot lose it.

[ I'm new to GitHub ]   [ I have an account ]
```

"I'm new to GitHub" shows a picture that leads to `https://github.com/signup`, and
the address in words. Below it:

- **This is my own PC** opens the address in the default browser, as D-088 g does
  for the sign-in, with the same warning: the browser stays signed in.
- **I have no phone here** opens it in a private Edge window. The page says to
  close that window afterwards, which ends the sign-in there. This is the only
  way in a browser that Gitbox offers for a lab PC.

The code of step 5 is asked for only after **My account is ready**, because it
works for 15 minutes and a sign-up can take longer.

### 6: Where is your project?

- **On this PC** opens Windows' own folder window. Gitbox checks the folder before
  anything goes to GitHub: is there a solution or project file; how many files and
  how large; what stays out and why (secrets, files over the limit, `.vs`, `bin`,
  `obj`, `packages`); is a database in use.
- **On GitHub** is the list of today.
- **I'm starting a new one** is steps 7 to 9 with an empty folder, in which the
  student makes the project with Visual Studio.

A folder with a `.git` is accepted. The page says that its files come along and its
history does not, and that both stay in the old folder.

### 7 and 8: The two visits to GitHub

Step 7 opens `github.com/new` with the name filled in and "private" chosen. The name
is made from the folder's, with letters that GitHub accepts.

Step 8 opens the app's page (`auth.app`, D-088 e). Gitbox recommends "All
repositories" there, so that this step never comes back, and says that "Only select
repositories" works too and then has to be repeated for each new project.

**Look again** asks GitHub for the list; Gitbox also looks by itself every few
seconds while the page waits, and goes on when the project appears. If the student
gave it another name, it shows the new projects and asks which one it is.

### 9: Copying

1. Download the empty project into a new folder in `source\repos`. If the chosen
   folder is there under the same name, the new one gets another name.
2. Copy the files. The original is only read.
3. Make the first checkpoint, "First version of StudentWeb".
4. Upload it, and ask GitHub whether it has arrived.

The last page says where the new folder is and that the old one is no longer the one
to work in. Databases stay on the PC as always, and the page offers the copy (D-086 u).

If GitHub's project is not empty, Gitbox copies nothing into it and says so.

### When it stops halfway

Nothing is remembered on the PC, because the next person may be somebody else. What
counts is on GitHub: an empty project in the list gets the button **Put my project
in it**, which goes on at step 6. A copy that was cut off is finished or removed at the
next start, as a download is (D-086 q). An upload that failed leaves a normal project
with a checkpoint that is not uploaded.

## The lab PC and the student's own PC

| | Lab PC, one shared account | Own PC |
|---|---|---|
| Who installs | An administrator, once, into Program Files | The student, by a double click, for their account |
| Sign-up and sign-in | Phone, or a private window | Phone, or the default browser |
| At the end | Signed out; removing the project is offered | Signed out |

The shared account on the lab PCs **is an administrator** (Nishant, 26 Dec 2026). So
Program Files protects nothing there: any student can replace Gitbox with a program that
takes the next one's sign-in. Gitbox cannot repair that. It is for whoever looks after the
PCs: a shared account without administrator rights closes this gap, and Gitbox works
with one.

## The download

**`GitboxSetup.exe`** does what `install.ps1` does (D-086 v), with the client ID and app
name inside. It asks "Is this your own PC, or one that others use too?". The answer
"others" needs an administrator; "my own" installs for the account and needs none.
Visual Studio's Git is enough (`FindGit`), so Git is not included. If there is none, the
setup says how to get it.

This changes D-086 v in two points. The client ID is built into the program, because a
settings file that an account can write is not trusted for it. And `gitbox.exe` is inside
the setup, so the setup downloads nothing.

**The page on Vercel** is static: one button, which leads to the latest GitHub release,
pictures of the "Run anyway" window, and the checksum. It holds no copy of the program.

"Run anyway" is not always there. Smart App Control and school policies can block an
unsigned program entirely. Only a code signature changes that, and it costs money.

## Approaches

| | For | Against |
|---|---|---|
| **A. Filled-in GitHub pages** (chosen) | No new permission; the student sees what is made in their name | Two short visits to GitHub |
| B. Gitbox creates the project through the API | One visit fewer | Needs the "Administration" permission, which also allows deleting projects; the app must still be installed |
| C. An OAuth app with `repo` | No step 8 | The sign-in reaches every project of the student, against D-088 c |

## Order

1. **On this PC**: steps 6 to 10. Useful to everybody who has an account. Built.
2. **I'm new to GitHub**: steps 3 to 5.
3. `GitboxSetup.exe`, and the first release.
4. The Vercel page.
5. A try with a classmate who has no account, on their own phone, with nobody helping.

## Tests

- The test GitHub gets: no projects, an empty one that appears late, one with another
  name, one that is not empty, an app that is not allowed yet.
- Folders: 0, 1 and several solutions; a `.git`; names with spaces and Hindi letters;
  a file in use; a file over 100 MB; a secret; too little space on the disk.
- After every case, also a cut in the middle: the original folder is the same, by hash.
- In the Windows VM: the folder window, the private window, both kinds of setup.

## Not certain yet

To be tried on a phone before building the step that needs it:

- GitHub refuses automated requests to its sign-up page, so the address was not checked
  beyond that. Whether a new student lands somewhere useful afterwards is unknown; the
  design does not rely on it.
- Answered on 26 Dec by Nishant on a phone: `github.com/new` keeps the name and "private",
  signed in and through a sign-in. With the GitHub app on the phone the address opened in
  Chrome. It was typed there, so a scanned picture may still open the app.
- Whether GitHub slows down many sign-ups from one school network.

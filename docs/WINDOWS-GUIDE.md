# Gitbox on Windows

For students who work on a project in Visual Studio, such as an ASP.NET Web
Forms site, on a PC that other people use too. Gitbox downloads the project
from GitHub, keeps copies of the work while you type, uploads what you
choose, and signs you out of GitHub again.

Setting up the PCs is a job for whoever looks after them:
[INSTALL.md](INSTALL.md#windows). Gitbox on Linux works differently; its
guide is [USER-GUIDE.md](USER-GUIDE.md).

## Start working

1. Open **Gitbox** from the Start menu. It opens a window with the projects
   on this PC, and says for each one whether all of its work is on GitHub.
   Choose **Open** beside yours.
2. If yours is not there, choose **Sign in to GitHub**. Scan the picture with
   your **phone**, or open github.com/login/device there, sign in and type the
   code that Gitbox shows. Gitbox then lists your projects: choose **Get**, and
   it downloads yours into `source\repos` in your user folder. You can also paste
   the address of a project. Do not sign in to GitHub in the PC's browser: that
   sign-in would stay there after you leave.
   A sign-in is good for one project. For another one you sign in again.
3. Choose **Open in Visual Studio**, and work as you always do. **Show the
   folder** opens it in the Explorer.

You can close the Gitbox window and go on working; open Gitbox again to have it
back, with what you had typed. A second, black window waits in the taskbar.
Leave it there: closing it ends the session. If no Gitbox window opens, the
black one says where the page is and shows a **page code** of nine letters and
numbers to type there. That is not the code for GitHub.

If Visual Studio offers to create a Git repository, say no. Gitbox keeps
the project's history in a place of its own, and stops saving when a second
one appears in the folder. The page then says so, and **Repair the folder** moves
the second one out of the way without deleting it.

### Your project is not on GitHub yet

You need a GitHub account, and your phone.

1. Choose **Sign in to GitHub** in Gitbox, then **On this PC**, and choose the
   folder of your project. Gitbox looks at it and says what goes to GitHub and
   what stays off it, such as key files, databases and files over 100 MB.
   It does not look into files: a password in `Web.config` goes along.
   If it names files that are not saved or still open, save everything, close
   Visual Studio, and choose **Look again**. A database can stay open for some
   minutes after that.
2. Choose **Put it on GitHub**. Scan the picture with your phone, and press
   **Create repository** there. The name and "Private" are filled in; leave the
   rest as it is, also the README.
3. If Gitbox asks to be let in, scan the second picture, choose **All
   repositories** and press **Install** or **Save**. With **Only select
   repositories** you do this again for each new project.
4. Gitbox goes on by itself, and ends at "Your project is on GitHub".

From then on, work in the new folder that Gitbox shows there. Your old one is as
it was. Keep it until you have seen your files on GitHub.

If you stop halfway, nothing is lost. The empty project is in the list the next
time you sign in, with the button **Put my project in it**.

### On your own PC

On the sign-in page, **This is my own PC** copies the code and opens GitHub in
your browser, so that you need no phone. Use it only where nobody else uses the
PC: the browser stays signed in to GitHub.

## While you work

**Copies come by themselves.** Every few minutes, and before anything that
changes your files, Gitbox makes a copy on the PC. While you are signed in
it also goes to GitHub, kept apart from your team's version. Both have what
you typed but have not saved in Visual Studio yet. So a crash, a power cut or a
forgotten upload costs you a few minutes at most.

> **Who can see it.** Everyone who can see the project on GitHub can see the
> backup too, half-finished work included. Gitbox deletes it when all
> your work is uploaded. It leaves out files that look like passwords or
> keys, and very large ones, and says which.

**Work** is the first view of the page. At the top it says how your project
stands and has one button for what comes next. Beside it you see where your
work is: saved, backed up, uploaded, and what your team has. Below it is what
you changed, page by page; press a row to see what was there before and what is
there now.

- **Save checkpoint** keeps the project as it is now, with a sentence on what you
  did. The checkpoint is on this PC until you upload it. **Undo** takes back the
  newest one as long as you have not uploaded it; your files stay as they are.
- **Upload** sends your checkpoints to GitHub, where your team and your
  teacher see them.
- **Get latest** brings in what others uploaded and says who did what. While you
  are signed in, Gitbox looks for it by itself every few minutes and tells you.
  **Undo** goes back to before, as long as you have done nothing since.
- **Undo changes** puts files back as they were at the last checkpoint. It first
  asks which ones, and keeps a copy. **Bring them back** is right there
  afterwards. If you changed one of the files in between, it asks which one to
  keep.

One press is enough. Gitbox asks only when you have to decide something, for
example when Visual Studio has something that is not saved yet. If it needs
GitHub and you are not signed in, it asks for the sign-in and then goes on by
itself.

**History** lists day by day what you and your team did. Press a line to see
which pages it changed. What can be undone has its button beside it. A
checkpoint that is on GitHub already is undone by a new one, so nobody loses
anything. At the side are the copies on this PC, each with what it was made
before. **Details** has the folder, your GitHub account, how much Gitbox shows,
and whether the page is light or dark. What you choose there is kept for your
GitHub account, not for the PC. **Help** explains the words, and copies a report
for somebody who helps you.

**The page took a break.** When nobody has used the PC for 15 minutes, in any
program, the page closes. Your files are as you left them. Choose **Open it
again**.

**When a teammate uploaded too.** Press **Upload** as always. Gitbox looks at
GitHub first, and if somebody was faster it offers to combine their work with
yours. Usually that is one more press, then run the site and upload. Where both
of you changed the same lines, it shows both versions of each file, with the
name of the person:

- **Keep both** when each of you added something, for example a page in the
  project file (`.csproj`).
- **Keep your version** or **Keep Rohan's version** keeps that whole file
  and leaves out what only the other one has.
- To mix them yourself, open the file in Visual Studio. Leave only the
  lines you want, delete the ones with `<<<<<<<`, `=======` and `>>>>>>>`,
  save, and choose **Use the file as I edited it**.

With **Look at the result** you see what the file has now, and with **Choose
again** you change your mind. Then **Finish combining**, run the site to see
that it works, and **Upload**. Until you finish, **Go back to before combining**
undoes it, and afterwards **Undo**, as long as it is not uploaded.

**Your database is a special case.** The `.mdf` file in `App_Data` does not
go to GitHub, because it is in use while your page runs. The page names it
and offers **Copy it to School.bak**. That copy goes to GitHub like any
other file. It does not follow later changes, so make it again when the
data matters. On another PC, **Make School.mdf from it** is the way back.

## When you leave

Choose **End session**. If everything is on GitHub, that one click ends it. If
something would stay on this PC only, Gitbox says what, before it ends, and
offers **Sign in to GitHub and back up**, **End anyway** and **Keep working**.

At the end it signs you out of GitHub and says whether GitHub has everything
and what is still not saved in Visual Studio. Read those lines before you
go. The last one says that you are signed out and that GitHub no longer
accepts the sign-in from this PC. If GitHub could not confirm that, it says
how to end the sign-in from your phone.

Before you end the session, **See what would be removed** on the same page
offers to take the project off the PC as well. **Details** has it too. It is
possible only when GitHub has all your work. Files that GitHub does not have, such as a database without
a copy, are listed first.

If you just walk away, Gitbox signs you out by itself:

| What happens | What Gitbox does |
|---|---|
| Windows is locked, or someone else signs in | last backup, then signs out |
| Nobody touches the keyboard or mouse for 15 minutes | last backup, then signs out |
| The PC goes to sleep, shuts down or Windows signs out | copy on the PC, then signs out. The backup of a few minutes earlier is the last one |

Your project stays open on the PC until you remove it. When you are back,
choose **Sign in to GitHub** on the page.

GitHub signs you out of Gitbox on every computer at once. If you end it in the
lab while it is still open at home, the page at home says that you were signed
out and since when your work there is not backed up. Sign in again there.

## On another PC, or after a crash

Open Gitbox and the same project there. When you sign in and GitHub has a
backup of work that was not uploaded, the page offers **Bring it back**. It
needs a project without changes of its own, so do it before you start
typing.

If Windows shut down, or Visual Studio was closed, before you had saved a
file, the page names it when you open the project on that PC again. **Bring
it back** puts what you had typed into the file.

Other copies on the same PC are in **History**, under **Copies on this PC**.
Gitbox puts the one you choose into a new folder, where you can compare and
take what you need, and leaves the
project alone. They stay for 30 days.

## When something goes wrong

- **"Gitbox is not set up here to sign in to GitHub."** Whoever looks after
  the PCs has to add the school's GitHub App.
- **The backup did not work.** The page says why, usually the network.
  Gitbox tries again after the next copy. Until then your work is only on
  this PC.
- **"GitHub does not show … to Gitbox."** Check the name first. If it is right,
  the project's owner has to let you or Gitbox in. The page has a message for
  them that you can copy.
- **"Saving is paused."** Another program made a history of its own in the
  folder. Choose **Repair the folder**.
- **"Newer work on GitHub."** Someone uploaded before you. Choose **Get
  latest**, then **Upload** again.
- **The same lines were changed twice.** Gitbox shows both versions. See
  "When a teammate uploaded too" under [While you work](#while-you-work).
- **Gitbox is waiting for Visual Studio.** A dialog is open there. Close it.
- **A file is in use.** Stop debugging in Visual Studio and try again.

## Without the page

The same things work in a terminal; `gitbox --help` has the full list.

```powershell
gitbox octo/StudentWeb                      # open the page
gitbox git octo/StudentWeb status           # what has changed
gitbox git octo/StudentWeb save -m "Login"  # a checkpoint
gitbox git octo/StudentWeb upload
gitbox git octo/StudentWeb backups          # earlier backups on GitHub
gitbox git octo/StudentWeb databases
gitbox recover list octo/StudentWeb         # copies on this PC
gitbox --list                               # projects on this PC
gitbox --destroy octo/StudentWeb            # take one off it
```

With `"ui": {"interface": "tui"}` in `%APPDATA%\Gitbox\config.json`, Gitbox
opens in the terminal instead of the browser.

## What Gitbox does not do

- **It cannot protect you from the PC itself.** On a shared Windows account
  a program that an earlier user left running can do what you can do: read
  your files, watch the screen and record what you type. Gitbox keeps your
  sign-in in a process of its own that ordinary programs cannot read, and
  off the disk. It does not make a PC you distrust safe.
- **It does not hide your project from the next person** until you remove
  it. Projects, their history and copies are ordinary files in the shared
  account.
- **It does not run Git hooks**, and refuses projects that need
  submodules or Git LFS.
- **It does not take over the history** of a folder with its own `.git`. If
  GitHub has the project, download it afresh through Gitbox. If not,
  [put it there](#your-project-is-not-on-github-yet): its files come along, and
  its history stays in the old folder.

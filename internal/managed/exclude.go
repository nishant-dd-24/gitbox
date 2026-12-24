package managed

// exclude is the ignore list that every managed project has from the
// start, in the metadata and not in the project (S8). Without it the first
// commit fails, because Visual Studio keeps files in .vs open for itself
// alone. It holds what Visual Studio and its tools make again by
// themselves, and what is only this PC's or this person's. A pattern
// without a slash matches at any depth. The project's own .gitignore
// counts as well, and files that are already in the repository stay. The
// list is short on purpose: a file that it names is not on GitHub, so it
// has no names here that a person might choose, such as Release.
const exclude = `# Written by Gitbox. Visual Studio makes these again, or they belong to this PC only.
.vs/
[Bb]in/
[Oo]bj/
[Pp]ackages/
!**/[Pp]ackages/build/
node_modules/
TestResults/
*.user
*.suo
*.userosscache
*.sln.docstates
*.rsuser
*.VC.db
*.VC.opendb
*.vspscc
*.vssscc
*.dbmdl
*.jfm
*.pidb
*.svclog
_ReSharper*/
*.DotSettings.user

# Databases: open for LocalDB alone while the page runs. Gitbox names them.
*.mdf
*.ldf
*.ndf

# These hold passwords.
*.pubxml.user
*.publishsettings

# Windows and editors
[Tt]humbs.db
[Dd]esktop.ini
~$*
*~RF*.TMP
`

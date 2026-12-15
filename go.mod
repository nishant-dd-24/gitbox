module github.com/nishant-dd-24/gitbox

go 1.26.0

// Go 1.25+ reads the cgroup CPU limit for GOMAXPROCS and keeps its files
// open, which takes the low descriptors a sandbox's first process needs.
// Gitbox keeps Go 1.22's behaviour here (D-065).
godebug (
	containermaxprocs=0
	updatemaxprocs=0
)

require github.com/charmbracelet/colorprofile v0.4.3

require (
	github.com/charmbracelet/x/ansi v0.12.0 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.30 // indirect
	github.com/xo/terminfo v1.0.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
)

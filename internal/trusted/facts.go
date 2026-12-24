//go:build !windows

package trusted

// Facts are the three things every interface tells the user about a
// Trusted session (addendum §6): the CLI prints them when the session
// opens, the TUI and the web interface keep them on the screen.
var Facts = []string{
	"Your editor, build tools and everything else you run work outside any sandbox, as you.",
	"Gitbox runs Git on this folder for you, and signs in to GitHub only inside a sandbox, for uploads and fetches.",
	"Trusted Mode does not isolate your programs: they can read and change your files and reach the network like any program you run.",
}

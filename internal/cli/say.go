package cli

import (
	"fmt"
	"io"

	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// sayf writes one of Gitbox's own messages. Errors and findings in it can
// carry text from the sandbox, a container engine or GitHub, so the whole
// message goes through textsafe: controls and bidirectional characters
// are shown, never acted on by the terminal (D-042).
func sayf(w io.Writer, format string, args ...any) {
	io.WriteString(w, textsafe.Text(fmt.Sprintf(format, args...), 0, ""))
}

// sayln is sayf with fmt.Sprintln's spacing.
func sayln(w io.Writer, args ...any) {
	io.WriteString(w, textsafe.Text(fmt.Sprintln(args...), 0, ""))
}

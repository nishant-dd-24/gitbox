package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// browserNote is what to know when the browser cannot open the file.
const browserNote = ""

// openBrowser opens path in the user's browser. Tests replace it.
var openBrowser = func(_ context.Context, path string) error { return winsys.OpenInBrowser(path) }

// hasDesktop reports whether somebody can see a browser that opens here.
func hasDesktop() bool { return winsys.HasDesktop() }

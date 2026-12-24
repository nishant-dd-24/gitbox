package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// browserNote is what to know when the browser cannot open the file.
const browserNote = ""

// openBrowser opens path in the user's browser. Tests replace it.
var openBrowser = func(_ context.Context, path string) error { return winsys.OpenInBrowser(path) }

// openWindow opens path in a window of its own (S-13). Tests replace it.
var openWindow = func(_ context.Context, path string) error { return winsys.OpenWindow(path, 1180, 740) }

// openGitHub opens GitHub's page for a sign-in code there.
func openGitHub() error { return winsys.OpenAddress(web.SignInPage) }

// hasDesktop reports whether somebody can see a browser that opens here.
func hasDesktop() bool { return winsys.HasDesktop() }

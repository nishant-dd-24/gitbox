package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/web"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// browserNote is what to know when the browser cannot open the file.
const browserNote = ""

// openBrowser opens path in the user's browser. Tests replace it.
var openBrowser = func(_ context.Context, path string) error { return winsys.OpenInBrowser(path) }

// openWindow opens path in a window of its own (S-13). Tests replace it.
var openWindow = func(_ context.Context, path string) error { return winsys.OpenWindow(path, 1180, 740) }

// openAddress opens a page of GitHub's there. Tests replace it.
var openAddress = winsys.OpenAddress

// openGitHub opens GitHub's page for a sign-in code there.
func openGitHub() error { return openAddress(web.SignInPage) }

// repoName is what a name on GitHub can be. None of it means anything in an
// address.
var repoName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// visitGitHub opens the page for a new project of a name, or the one where
// the student lets app, the GitHub App's short name, into their projects.
func visitGitHub(app string) func(what, name string) error {
	return func(what, name string) error {
		switch {
		case what == "new" && repoName.MatchString(name):
			return openAddress("https://github.com/new?name=" + name + "&visibility=private")
		case what == "allow" && app != "": // the settings were checked for it
			return openAddress("https://github.com/apps/" + app + "/installations/new")
		}
		return errors.New("not a page of GitHub's that Gitbox opens")
	}
}

// folderTime is how long the window for a folder stays without an answer.
const folderTime = time.Hour

// canPick is whether somebody sees that window. Tests replace it.
var canPick = hasDesktop

// pickFolder has the student choose a folder in Windows' own window, which
// is in a process of its own: other programs' extensions are loaded there.
// "" is that they closed it. Tests replace it.
var pickFolder = func(ctx context.Context) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", noWindow(err.Error())
	}
	// The process ends with this pipe: at the end of ctx, and when Gitbox is
	// killed.
	in, tether, err := os.Pipe()
	if err != nil {
		return "", noWindow(err.Error())
	}
	defer in.Close()
	defer tether.Close()
	defer context.AfterFunc(ctx, func() { tether.Close() })()
	var out, errb bytes.Buffer
	c := exec.Command(self, "__folder")
	c.Stdin, c.Stdout, c.Stderr = in, &out, &errb
	err = winproc.Run(ctx, c, folderTime)
	var path string
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(err, winproc.ErrTimeLimit):
		return "", nil // nobody is there
	case err != nil:
		return "", noWindow(strings.TrimSpace(err.Error() + "\n" + errb.String()))
	}
	if err := json.Unmarshal(out.Bytes(), &path); err != nil {
		return "", noWindow("its answer: " + err.Error())
	}
	return path, nil
}

func noWindow(why string) error {
	return &app.Problem{What: "Gitbox could not show the window for folders.", Safe: "Nothing was copied, and your folder is as it was.",
		Next: "Try again. If it happens again, end Gitbox and open it from the Start menu.", Details: why}
}

// hasDesktop reports whether somebody can see a browser that opens here.
func hasDesktop() bool { return winsys.HasDesktop() }

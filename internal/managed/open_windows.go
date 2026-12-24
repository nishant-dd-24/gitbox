package managed

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/vstudio"
	"github.com/nishant-dd-24/gitbox/internal/winproc"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// Opening the project (S-05): in Visual Studio, or its folder. What is opened
// is found here; whoever asks can only choose among it.

// ErrNoEditor is that there is no Visual Studio on this PC.
var ErrNoEditor = errors.New("Gitbox found no Visual Studio on this PC")

// HasEditor is whether there is a Visual Studio on this PC.
func HasEditor() bool { return len(vstudio.Installed()) > 0 }

// Solutions are the project's solutions, with forward slashes.
func (p *Project) Solutions() []string { return vstudio.Solutions(p.Folder) }

// OpenFolder shows the project's folder.
func (p *Project) OpenFolder() error { return winsys.OpenFolder(p.Folder) }

// ShowEditor brings the Visual Studio window to the front that has solution
// open, one of Solutions, or any of them for "". It says whether there is one.
func (p *Project) ShowEditor(self, solution string) bool {
	windows, err := vstudio.Windows()
	if err != nil || len(windows) == 0 {
		return false
	}
	args := []string{"__vs", vstudio.DoShow, filepath.Join(p.Folder, filepath.FromSlash(solution))}
	for _, w := range windows {
		args = append(args, strconv.FormatUint(uint64(w), 10))
	}
	c := exec.Command(self, args...)
	c.Dir, c.Env = p.dir, winproc.Env(baseEnv(p.git))
	out := &capped{n: vstudio.MaxAnswer}
	c.Stdout = out
	winproc.Run(context.Background(), c, vstudio.TimeLimit) // what was said until then counts
	return slices.ContainsFunc(vstudio.Parse(&out.Buffer), func(w vstudio.Window) bool { return w.Shown })
}

// startsWithin is how long Visual Studio may take to show the solution.
const startsWithin = 90 * time.Second

// OpenInEditor starts Visual Studio with solution, one of Solutions. Windows
// leaves the window of a program that a page asked for behind that page, so
// it is brought to the front once it has the solution open.
func (p *Project) OpenInEditor(self, solution string) error {
	if !slices.Contains(p.Solutions(), solution) {
		return errors.New(solution + " is not there any more")
	}
	local := filepath.FromSlash(solution)
	if link, err := fsafe.LinkOnTheWay(p.Folder, local); err != nil {
		return err
	} else if link {
		return errors.New(solution + " is behind a link")
	}
	file := filepath.Join(p.Folder, local)
	vs, ok := vstudio.For(file, vstudio.Installed())
	if !ok {
		return ErrNoEditor
	}
	if err := winsys.OpenWith(vs.Program, file); err != nil {
		return err
	}
	go func() {
		for end := time.Now().Add(startsWithin); time.Now().Before(end); {
			time.Sleep(1500 * time.Millisecond)
			if p.ShowEditor(self, solution) {
				return
			}
		}
	}()
	return nil
}

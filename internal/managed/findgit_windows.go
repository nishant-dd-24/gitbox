package managed

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// ErrNoGit: neither Git for Windows nor Visual Studio's own Git is there.
var ErrNoGit = errors.New("no Git was found: neither Git for Windows, installed for all users, nor the Git that comes with Visual Studio. An administrator can add \"Git for Windows\" in the Visual Studio Installer, under Individual components")

// vsGit is where Visual Studio keeps its own Git.
const vsGit = `Common7\IDE\CommonExtensions\Microsoft\TeamFoundation\Team Explorer\Git\cmd\git.exe`

// FindGit returns the git.exe to use: Git for Windows if it is installed
// for all users, else the one that comes with Visual Studio, the newest
// first. Only an administrator can change either. PATH and the user's own
// settings are not asked: on a shared account an earlier user could have
// put anything there (S6).
func FindGit() (string, error) {
	var found []string
	if d, err := winsys.MachineString(`SOFTWARE\GitForWindows`, "InstallPath"); err == nil {
		found = append(found, filepath.Join(d, "cmd", "git.exe"))
	}
	if pf, err := winsys.MachineString(`SOFTWARE\Microsoft\Windows\CurrentVersion`, "ProgramFilesDir"); err == nil {
		vs, _ := filepath.Glob(filepath.Join(pf, "Microsoft Visual Studio", "*", "*", vsGit))
		// "18" is newer than "2022": since then the folder has the
		// version's number and not its year.
		sort.SliceStable(vs, func(i, j int) bool { return vsAge(vs[i]) > vsAge(vs[j]) })
		found = append(found, vs...)
	}
	for _, p := range found {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && filepath.IsAbs(p) {
			return p, nil
		}
	}
	return "", ErrNoGit
}

func vsAge(p string) string {
	_, rest, _ := strings.Cut(p, `Microsoft Visual Studio\`)
	v, _, _ := strings.Cut(rest, `\`)
	if len(v) == 4 { // a year
		return "0" + v
	}
	return "1" + strings.Repeat("0", max(0, 4-len(v))) + v
}

// baseEnv is what a program that Gitbox starts in Managed Mode gets: the
// variables that Windows programs need, and a PATH with git's own folder
// and Windows' only.
func baseEnv(gitExe string) []string {
	win := winsys.SystemDirectory()
	env := []string{
		"PATH=" + strings.Join([]string{filepath.Dir(gitExe), win, filepath.Dir(win)}, ";"),
		"SystemRoot=" + filepath.Dir(win), "windir=" + filepath.Dir(win), "PATHEXT=.COM;.EXE",
	}
	for _, v := range []string{"SystemDrive", "ComSpec", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "ProgramData",
		"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS", "USERNAME", "COMPUTERNAME"} {
		if x := os.Getenv(v); x != "" {
			env = append(env, v+"="+x)
		}
	}
	return env
}

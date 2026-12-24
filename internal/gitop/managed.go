package gitop

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// ManagedConfig is what Gitbox sets for every git command in Managed Mode
// (D-086), where Gitbox owns the repository's metadata and no program of
// the user's plays a part: no hook, monitor, credential helper or
// transport, and nothing that goes on in the background after a command.
var ManagedConfig = [][2]string{
	{"core.hooksPath", "/dev/null"},
	{"core.fsmonitor", "false"},
	{"core.askPass", ""},
	{"core.sshCommand", ""},
	{"credential.helper", ""},
	{"protocol.allow", "never"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	{"submodule.recurse", "false"},
	{"fetch.recurseSubmodules", "false"},
	{"commit.gpgSign", "false"},
	{"tag.gpgSign", "false"},
	// The user's own lists would come from their home directory.
	{"core.excludesFile", "/dev/null"},
	{"core.attributesFile", "/dev/null"},
	// Files as Git for Windows keeps them (WINDOWS.md S12): CRLF here and
	// LF in the repository, no links, no executable bit, paths longer
	// than 260 characters.
	{"core.autocrlf", "true"},
	{"core.symlinks", "false"},
	{"core.fileMode", "false"},
	{"core.longPaths", "true"},
	{"core.protectNTFS", "true"},
}

// RunManaged is Run for Managed Mode: the metadata is in gitDir, which
// Gitbox made, and the files are in workTree, which holds no .git. Fetch
// and upload are refused, and get latest is only its local half, as with
// RunNative. Git reads no configuration but ManagedConfig and the
// repository's own file.
func RunManaged(gitDir, workTree string, in io.Reader) *Result {
	return run(func() (*gitRunner, *Result) { return openManaged(gitDir, workTree) }, "", true, in)
}

func openManaged(gitDir, workTree string) (*gitRunner, *Result) {
	for name, wantDir := range map[string]bool{"HEAD": false, "config": false, "objects": true, "refs": true} {
		fi, err := os.Lstat(filepath.Join(gitDir, name))
		if err != nil || fi.IsDir() != wantDir || !wantDir && !fi.Mode().IsRegular() {
			return nil, fail(ErrNotRepository, "Gitbox's copy of the project's history is incomplete")
		}
	}
	if fi, err := os.Lstat(workTree); err != nil || !fi.IsDir() {
		return nil, fail(ErrNotRepository, "the project's folder is gone")
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fail(ErrNoGit, "")
	}
	g := &gitRunner{bin: bin, dir: workTree, gitDir: gitDir, clean: true, base: ManagedEnv(gitDir, workTree)}
	g.cfg = ManagedArgs()
	return g, nil
}

// ManagedArgs is ManagedConfig as arguments of git.
func ManagedArgs() []string {
	var out []string
	for _, kv := range ManagedConfig {
		out = append(out, "-c", kv[0]+"="+kv[1])
	}
	return out
}

// ManagedEnv tells a git command where the repository is, and that no
// configuration but its own counts.
func ManagedEnv(gitDir, workTree string) []string {
	return []string{
		"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + workTree,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + "/dev/null", "GIT_ATTR_NOSYSTEM=1",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_PROTOCOL_FROM_USER=0",
	}
}

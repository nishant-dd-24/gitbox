package gitop

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// TransferConfig is what Gitbox sets for every git command in a transfer
// repository, on the command line and again in the configuration file it
// writes (D-072), except core.alternateRefsCommand, which is set on the
// command line only (see TransferFileSkips). Nothing the user or the native repository configures
// can name a program here: hooks, a file-system monitor, a credential
// helper, the commands git runs to list an alternate's references, and
// every transport but HTTP to the broker are turned off.
var TransferConfig = [][2]string{
	{"core.hooksPath", "/dev/null"},
	{"core.fsmonitor", "false"},
	{"core.alternateRefsCommand", "true"},
	{"core.askPass", ""},
	{"core.sshCommand", ""},
	{"credential.helper", ""},
	{"protocol.allow", "never"},
	{"protocol.http.allow", "always"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	{"fetch.recurseSubmodules", "false"},
	{"fetch.writeCommitGraph", "false"},
	{"push.recurseSubmodules", "no"},
	{"push.gpgSign", "false"},
	{"http.followRedirects", "false"},
	{"transfer.credentialsInUrl", "die"},
}

// TransferFileSkips are the TransferConfig keys left out of the file. In
// the sandbox the alternate's references are not listed at all (its
// repository is not there, only its objects); on the host the local
// `git push` into the transfer repository lists them with git's default
// command, so that push sends only what is new.
var TransferFileSkips = map[string]bool{"core.alternateRefsCommand": true}

// RunTransfer carries out one fetch or push in a transfer repository
// (Trusted Mode, D-072): a bare repository at dir that Gitbox created,
// whose objects/info/alternates lists the native repository's objects.
// Git reads neither the system nor the user's configuration, and only
// TransferConfig plus the repository's own file, which Gitbox wrote.
// Any other operation is refused: everything else in Trusted Mode runs
// as the user's own git, outside the sandbox.
func RunTransfer(dir, remote string, in io.Reader) *Result {
	req, err := ParseRequest(in)
	if err != nil {
		return fail(ErrBadRequest, err.Error())
	}
	if req.Op != OpFetch && req.Op != OpPush {
		return fail(ErrBadRequest, req.Op+" does not run in a transfer repository")
	}
	if remote == "" {
		return fail(ErrBadRequest, req.Op+" needs the broker")
	}
	g, res := openBare(dir)
	if res != nil {
		return res
	}
	r := &Result{Version: Version}
	var oerr *Error
	switch req.Op {
	case OpFetch:
		r.Branches, oerr = g.fetch(remote)
	case OpPush:
		r.Moved, oerr = g.push(remote, req.Branch, req.Lease)
	}
	if oerr != nil {
		return &Result{Version: Version, Error: oerr}
	}
	return r
}

// openBare opens the transfer repository at dir: a directory with HEAD,
// config and objects/, and no .git of its own.
func openBare(dir string) (*gitRunner, *Result) {
	for name, wantDir := range map[string]bool{"HEAD": false, "config": false, "objects": true, "refs": true} {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || fi.IsDir() != wantDir || fi.Mode()&os.ModeSymlink != 0 {
			return nil, fail(ErrNotRepository, "not a transfer repository")
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return nil, fail(ErrNotRepository, "not a transfer repository")
	}
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fail(ErrNoGit, "")
	}
	g := &gitRunner{bin: bin, dir: dir, gitDir: dir, clean: true, base: []string{
		"GIT_DIR=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_ATTR_NOSYSTEM=1", "GIT_PROTOCOL_FROM_USER=0",
	}}
	for _, kv := range TransferConfig {
		g.cfg = append(g.cfg, "-c", kv[0]+"="+kv[1])
	}
	return g, nil
}

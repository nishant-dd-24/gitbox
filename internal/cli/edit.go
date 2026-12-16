package cli

import (
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
)

// editors are tried in this order, inside the sandbox, when the
// configuration names none (D-070).
var editors = []string{"nvim", "vim", "vi", "nano"}

// findEditor is the script that runs the first editor the sandbox has.
// It is constant: the path and the names reach it as arguments, never
// as part of the script.
const findEditor = `f=$1; shift
for e in "$@"; do
  if command -v "$e" >/dev/null 2>&1; then exec "$e" "$f"; fi
done
echo "gitbox: no terminal editor in the sandbox (looked for: $*). Set the editor key in the configuration, for example \"editor\": [\"nvim\"]." >&2
exit 127`

// editPath checks a path given to `gitbox edit` and returns it as the
// editor gets it: relative to the workspace and inside it, and after
// "./" when it starts with "-", so no editor reads it as an option.
func editPath(p string) (string, error) {
	if p == "" {
		return ".", nil
	}
	if !utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) }) {
		return "", errors.New("the path has a control character")
	}
	if strings.HasPrefix(p, "/") {
		return "", errors.New("the path must be relative to the workspace, such as src/main.go")
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", errors.New("the path leaves the workspace")
	}
	if strings.HasPrefix(c, "-") {
		c = "./" + c
	}
	return c, nil
}

// editorArgs is the command a `gitbox edit` session runs: the
// configured editor with the path after it, or the search for one.
// getenv reads VISUAL and EDITOR, each used only when it is one word.
func editorArgs(cfg *config.Config, p string, getenv func(string) string) ([]string, error) {
	f, err := editPath(p)
	if err != nil {
		return nil, err
	}
	if len(cfg.Editor) > 0 {
		return append(append([]string(nil), cfg.Editor...), f), nil
	}
	var names []string
	for _, k := range []string{"VISUAL", "EDITOR"} {
		v := getenv(k)
		if v != "" && !strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == 0x7f }) && !strings.HasPrefix(v, "-") {
			names = append(names, v)
		}
	}
	names = append(names, editors...)
	return append([]string{"sh", "-c", findEditor, "gitbox-edit", f}, names...), nil
}

// editCommand is how the TUI asks for an editor's session: this same
// program, run as 'gitbox edit' with the TUI's own configuration, backend,
// profile and repository, so the editor runs in its own sandbox under
// the same rules (D-070). An empty path opens the workspace.
func editCommand(opts *Options, repo, path string) []string {
	args := []string{"edit"}
	if opts.ConfigPath != "" {
		args = append(args, "--config", opts.ConfigPath)
	}
	if opts.Backend != "" {
		args = append(args, "--backend", opts.Backend)
	}
	if opts.Profile != "" {
		args = append(args, "--profile", opts.Profile)
	}
	args = append(args, repo)
	if path != "" {
		args = append(args, "--", path)
	}
	return args
}

// shellWords joins args as a POSIX shell would read them back, for a
// command shown to copy into a terminal.
func shellWords(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = textsafe.ShellQuote(a)
	}
	return strings.Join(q, " ")
}

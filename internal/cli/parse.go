package cli

import (
	"errors"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// keepTake maps the words of --keep to the protocol's.
var keepTake = map[string]string{"mine": gitop.TakeOurs, "theirs": gitop.TakeTheirs, "both": gitop.TakeBoth, "edited": gitop.TakeEdited}

// parseUI parses `gitbox ui OWNER/REPO|default [--config P] [--profile P]
// [--log-file F] [--web [--ui-port N] [--no-open]]`.
func parseUI(args []string) (*Options, error) {
	o := &Options{Command: CmdUI}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		value := func() (string, error) {
			if !hasVal {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
					return "", usageErr("%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if val == "" {
				return "", usageErr("%s needs a value", name)
			}
			return val, nil
		}
		var err error
		switch {
		case name == "--config":
			o.ConfigPath, err = value()
		case name == "--profile":
			if o.Profile, err = value(); err == nil && o.Profile != "strict" && o.Profile != "standard" {
				err = usageErr("unknown profile %q (want strict or standard)", o.Profile)
			}
		case name == "--log-file":
			o.LogFile, err = value()
		case a == "--web":
			o.Web = true
		case a == "--no-open":
			o.NoOpen = true
		case name == "--ui-port":
			var v string
			if v, err = value(); err == nil {
				n, perr := strconv.Atoi(v)
				if perr != nil || n < 1 || n > 65535 {
					err = usageErr("--ui-port wants a port from 1 to 65535, got %q", v)
				}
				o.UIPort = n
			}
		case strings.HasPrefix(a, "-"):
			err = usageErr("ui: unknown option %q", a)
		case o.Repo != "":
			err = usageErr("ui takes one workspace, got %q and %q", o.Repo, a)
		default:
			o.Repo = a
		}
		if err != nil {
			return nil, err
		}
	}
	if (o.UIPort != 0 || o.NoOpen) && !o.Web {
		return nil, usageErr("--ui-port and --no-open go with --web")
	}
	switch o.Repo {
	case "":
		if defaultMode == ModeManaged && o.Web {
			break // Home, where a project is chosen
		}
		return nil, usageErr("ui needs a workspace: OWNER/REPO or default")
	case "default":
		o.Repo = ""
	}
	return o, nil
}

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

func workspaceName(repo string) string {
	if repo == "" {
		return "default"
	}
	return repo
}

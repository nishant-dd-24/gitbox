//go:build !windows

package backend

import (
	"regexp"

	"github.com/nishant-dd-24/gitbox/internal/sandboxfs"
)

var termRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// SandboxEnv builds the sandbox environment from scratch (DESIGN §5). Only
// TERM is taken from the caller, and only if it is a plain terminal name.
func SandboxEnv(sessionID, shell, term string, extra map[string]string) map[string]string {
	env := map[string]string{
		"PATH":                "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME":                sandboxfs.HomeDir,
		"USER":                sandboxfs.UserName,
		"LOGNAME":             sandboxfs.UserName,
		"SHELL":               shell,
		"LANG":                "C.UTF-8",
		"GIT_CONFIG_NOSYSTEM": "1",
		"PWD":                 "/workspace", // the backends start there too
		"GITBOX_SESSION":      sessionID,
	}
	if termRe.MatchString(term) {
		env["TERM"] = term
	} else {
		env["TERM"] = "xterm-256color"
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

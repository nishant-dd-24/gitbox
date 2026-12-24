//go:build !windows

package session

import (
	"fmt"

	"github.com/nishant-dd-24/gitbox/internal/logx"
)

// installScriptsOffEnv is what turns package install scripts off in a
// session (D-044). Each variable was checked against the package manager
// it names, with a project configuration file that turns scripts back on:
// the environment wins for all three (TestInstallScriptsOffEnv).
//
//   - npm_config_ignore_scripts: npm, and pnpm, which reads npm's settings
//   - YARN_IGNORE_SCRIPTS: Yarn 1 ("classic"), which ignores the npm one
//   - YARN_ENABLE_SCRIPTS: Yarn 2 and later; not checked here (UNVERIFIED)
//
// This is a default, not a wall: code inside the sandbox can unset these
// variables, and other installers (pip building a source package, cargo
// build scripts, go generate, make) are not covered.
var installScriptsOffEnv = map[string]string{
	"npm_config_ignore_scripts": "true",
	"YARN_IGNORE_SCRIPTS":       "true",
	"YARN_ENABLE_SCRIPTS":       "false",
}

// InstallScriptsDefault reports whether install scripts run by default
// in a profile: off in strict, on in standard (D-044).
func InstallScriptsDefault(profile string) bool {
	return profile != "strict"
}

// installScriptsState is the value recorded in session.json.
func installScriptsState(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// installScriptsNotice tells the user when scripts are off, and when a
// flag turned them on against the profile, at the start of the session.
func installScriptsNotice(p Params, log *logx.Logger) {
	switch {
	case !p.InstallScripts:
		log.Infof("package install scripts are off (npm, pnpm, Yarn)")
		how := "the strict profile"
		if p.InstallScriptsByFlag {
			how = "--no-install-scripts"
		}
		fmt.Fprintf(p.Stderr, "gitbox: package install scripts are off in this session (%s): npm, pnpm and Yarn will not run them. --install-scripts turns them on for one session.\n", how)
	case p.InstallScriptsByFlag:
		log.Infof("package install scripts are on (--install-scripts)")
		fmt.Fprintln(p.Stderr, "gitbox: package install scripts are on in this session (--install-scripts): a package you install can run its own code.")
	}
}

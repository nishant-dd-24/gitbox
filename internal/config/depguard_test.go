package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// thirdPartyAllowed are the only packages that may import a third-party
// module, directly or not: the interfaces that draw, and the command
// that links them (D-065). Every package that enforces isolation,
// credentials, egress or recovery stays on the standard library (D-002).
var thirdPartyAllowed = []string{"internal/tui", "internal/web", "internal/cli", "cmd/gitbox"}

func goTool(t *testing.T) string {
	if p := filepath.Join(runtime.GOROOT(), "bin", "go"); p != "" {
		if _, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	return p
}

func goList(t *testing.T, goos string, args ...string) []string {
	t.Helper()
	c := exec.Command(goTool(t), append([]string{"list"}, args...)...)
	c.Dir = "../.."
	c.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("go list %v: %v", args, err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func TestThirdPartyStaysInTheInterfaces(t *testing.T) {
	// Each system builds files of its own, so both are looked at wherever
	// the test runs.
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) { thirdPartyStaysOut(t, goos) })
	}
}

func thirdPartyStaysOut(t *testing.T, goos string) {
	var mods []string
	for _, m := range goList(t, goos, "-m", "-f", "{{if not .Main}}{{.Path}}{{end}}", "all") {
		if m != "" {
			mods = append(mods, m)
		}
	}
	thirdParty := func(pkg string) bool {
		for _, m := range mods {
			if pkg == m || strings.HasPrefix(pkg, m+"/") {
				return true
			}
		}
		return false
	}
	const self = "github.com/nishant-dd-24/gitbox/"
	seen := false
	for _, line := range goList(t, goos, "-f", "{{.ImportPath}} {{join .Deps \" \"}}", "./...") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pkg := strings.TrimPrefix(fields[0], self)
		allowed := false
		for _, a := range thirdPartyAllowed {
			if pkg == a || strings.HasPrefix(pkg, a+"/") {
				allowed = true
			}
		}
		for _, dep := range fields[1:] {
			if !thirdParty(dep) {
				continue
			}
			if pkg == "internal/tui/theme" {
				seen = true
			}
			if !allowed {
				t.Errorf("%s imports %s", pkg, dep)
				break
			}
		}
	}
	if !seen {
		t.Error("the check found no third-party import in internal/tui/theme, so it checks nothing")
	}
}

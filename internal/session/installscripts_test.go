//go:build !windows

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstallScriptsDefault(t *testing.T) {
	if InstallScriptsDefault("strict") {
		t.Error("strict: scripts on, want off")
	}
	if !InstallScriptsDefault("standard") {
		t.Error("standard: scripts off, want on")
	}
}

// TestInstallScriptsOffEnv installs a local package whose postinstall
// script leaves a mark, with each package manager found on PATH, with
// and without installScriptsOffEnv. The project's own .npmrc and .yarnrc
// turn scripts back on, so the test also shows that the environment wins.
// It needs no network: the dependency is a local directory.
func TestInstallScriptsOffEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("runs package managers")
	}
	tried := 0
	for _, pm := range []struct {
		name string
		args []string
	}{
		{"npm", []string{"install", "--offline", "--no-audit", "--no-fund"}},
		{"pnpm", []string{"install", "--offline"}},
		{"yarn", []string{"install", "--offline", "--no-lockfile"}},
	} {
		path, err := exec.LookPath(pm.name)
		if err != nil {
			t.Logf("%s not found; skipped", pm.name)
			continue
		}
		tried++
		for _, off := range []bool{false, true} {
			ran, out := installAndCheck(t, path, pm.args, off)
			if off && ran {
				t.Errorf("%s ran the install script with scripts off:\n%s", pm.name, out)
			}
			if !off && !ran {
				// Without the variables the script must run, or the test
				// above proves nothing for this package manager.
				t.Errorf("%s did not run the install script with scripts on:\n%s", pm.name, out)
			}
		}
	}
	if tried == 0 {
		t.Skip("no package manager on PATH")
	}
}

func installAndCheck(t *testing.T, pm string, args []string, off bool) (bool, string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, s string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("dep/package.json", `{"name":"dep","version":"1.0.0","scripts":{"postinstall":"node -e \"require('fs').writeFileSync(process.env.GITBOX_TEST_MARK,'ran')\""}}`)
	write("app/package.json", `{"name":"app","version":"1.0.0","dependencies":{"dep":"file:../dep"},"pnpm":{"onlyBuiltDependencies":["dep"]}}`)
	write("app/.npmrc", "ignore-scripts=false\n")
	write("app/.yarnrc", "ignore-scripts false\n")
	mark := filepath.Join(dir, "mark")
	cmd := exec.Command(pm, args...)
	cmd.Dir = filepath.Join(dir, "app")
	home := filepath.Join(dir, "home")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home,
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"npm_config_cache=" + filepath.Join(home, ".npm"),
		"YARN_CACHE_FOLDER=" + filepath.Join(home, ".yarn-cache"),
		"GITBOX_TEST_MARK=" + mark,
	}
	if off {
		for k, v := range installScriptsOffEnv {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", pm, args, err, out)
	}
	_, err = os.Stat(mark)
	return err == nil, string(out)
}

//go:build !windows

package installer

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func must(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	out, err := run(t, dir, env, name, args...)
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return out
}

func TestBuildReleaseIsReproducible(t *testing.T) {
	if testing.Short() {
		t.Skip("builds six binaries")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, out := range []string{a, b} {
		must(t, "../..", nil, "sh", "scripts/build-release.sh", "v0.0.1", out, "0123456789ab", "1700000000")
	}
	sa, _ := os.ReadFile(filepath.Join(a, "SHA256SUMS"))
	sb, _ := os.ReadFile(filepath.Join(b, "SHA256SUMS"))
	if string(sa) != string(sb) || strings.Count(string(sa), "\n") != 3 {
		t.Fatalf("not reproducible:\n%s\n%s", sa, sb)
	}
	name := "gitbox-v0.0.1-linux-" + runtime.GOARCH + ".tar.gz"
	if list := must(t, a, nil, "tar", "-tvzf", name); !strings.Contains(list, " 0/0 ") || len(strings.Fields(strings.TrimSpace(must(t, a, nil, "tar", "-tzf", name)))) != 3 {
		t.Fatalf("archive:\n%s", list)
	}
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		must(t, a, nil, "tar", "-xzf", name, "gitbox")
		if v := must(t, a, nil, "./gitbox", "--version"); !strings.HasPrefix(v, "gitbox v0.0.1 (commit 0123456789ab") {
			t.Fatalf("version: %q", v)
		}
	}
	if list := must(t, a, nil, "tar", "-tzf", "gitbox-v0.0.1-windows-amd64.tar.gz"); list != "gitbox.exe\nLICENSE\nREADME.md\n" {
		t.Fatalf("the archive for Windows: %q", list)
	}
	if out, err := run(t, "../..", nil, "sh", "scripts/build-release.sh", "v0.0.1", a); err == nil || !strings.Contains(out, "exists") {
		t.Fatalf("reused output directory: %v %s", err, out)
	}
	if out, err := run(t, "../..", nil, "sh", "scripts/build-release.sh", "main", b+"x"); err == nil || !strings.Contains(out, "not a release version") {
		t.Fatalf("bad version: %v %s", err, out)
	}
}

// signFixture is a copy of this source tree as a git repository with the
// tag v0.0.1, its installers carrying signers; a draft release built from
// it as CI would; and a stand-in for gh that serves that draft.
type signFixture struct {
	repo, draft, bin string
	env              []string
}

func newSignFixture(t *testing.T, signers string, keygen bool) *signFixture {
	if testing.Short() {
		t.Skip("builds release archives")
	}
	need(t, "git")
	f := &signFixture{repo: filepath.Join(t.TempDir(), "repo"), draft: t.TempDir(), bin: t.TempDir()}
	src, _ := filepath.Abs("../..")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		// In a linked worktree .git is a file. Copied, it would let the
		// commit and the tag below land in the real repository.
		if rel == ".git" && !d.IsDir() {
			return nil
		}
		if d.IsDir() && (rel == ".git" || rel == "bin") {
			return filepath.SkipDir
		}
		dst := filepath.Join(f.repo, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fi, _ := d.Info()
		return os.WriteFile(dst, b, fi.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]string{"install.sh": "\nSIGNERS='", "install.ps1": "\n$Signers = '"} {
		b, _ := os.ReadFile(filepath.Join(f.repo, name))
		s := strings.Replace(string(b), key+"'", key+signers+"'", 1)
		if signers != "" && s == string(b) {
			t.Fatalf("%s has no place for the key", name)
		}
		os.WriteFile(filepath.Join(f.repo, name), []byte(s), 0o755)
		os.WriteFile(filepath.Join(f.draft, name), []byte(s), 0o644)
	}
	gover := strings.TrimPrefix(strings.TrimSpace(must(t, f.repo, nil, "go", "env", "GOVERSION")), "go")
	os.WriteFile(filepath.Join(f.repo, ".go-version"), []byte(gover+"\n"), 0o644)
	git := []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null"}
	must(t, f.repo, git, "git", "init", "-q")
	must(t, f.repo, git, "git", "add", "-A")
	must(t, f.repo, git, "git", "commit", "-q", "-m", "release")
	must(t, f.repo, git, "git", "tag", "v0.0.1")

	// The draft, as the release workflow makes it.
	ci := filepath.Join(t.TempDir(), "dist")
	must(t, f.repo, nil, "sh", "scripts/build-release.sh", "v0.0.1", ci)
	for _, n := range []string{"SHA256SUMS", "gitbox-v0.0.1-linux-amd64.tar.gz", "gitbox-v0.0.1-linux-arm64.tar.gz", "gitbox-v0.0.1-windows-amd64.tar.gz"} {
		b, _ := os.ReadFile(filepath.Join(ci, n))
		os.WriteFile(filepath.Join(f.draft, n), b, 0o644)
	}
	os.WriteFile(filepath.Join(f.draft, ".draft"), []byte("true\n"), 0o644)

	os.WriteFile(filepath.Join(f.bin, "gh"), []byte(`#!/bin/sh
case "$1 $2" in
"release view") cat "$FAKE_DRAFT/.draft" ;;
"release download")
	while [ $# -gt 0 ]; do [ "$1" = --dir ] && d=$2; shift; done
	cp "$FAKE_DRAFT"/gitbox-*.tar.gz "$FAKE_DRAFT/SHA256SUMS" "$FAKE_DRAFT/install.sh" "$FAKE_DRAFT/install.ps1" "$d/" ;;
"release upload") cp "$4" "$FAKE_DRAFT/" ;;
*) echo "fake gh: $*" >&2; exit 2 ;;
esac
`), 0o755)
	if keygen {
		os.WriteFile(filepath.Join(f.bin, "ssh-keygen"), []byte("#!/bin/sh\necho fake ssh-keygen >&2\nexit 1\n"), 0o755)
	}
	f.env = []string{"PATH=" + f.bin + ":" + os.Getenv("PATH"), "FAKE_DRAFT=" + f.draft, "TMPDIR=" + t.TempDir()}
	return f
}

func (f *signFixture) sign(t *testing.T, key string) (string, error) {
	return run(t, f.repo, f.env, "sh", "scripts/sign-release.sh", "v0.0.1", key)
}

func signRefused(t *testing.T, out string, err error, why string) {
	t.Helper()
	if err == nil || !strings.Contains(out, why) || !strings.Contains(out, "nothing was signed") {
		t.Fatalf("want refusal %q: %v\n%s", why, err, out)
	}
}

// The checks before signing, with a stand-in for ssh-keygen that fails
// if it is ever reached.
func TestSignReleaseRefuses(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	os.WriteFile(key, []byte("x"), 0o600)

	f := newSignFixture(t, "", true)
	out, err := f.sign(t, key)
	signRefused(t, out, err, "has no release key")

	f = newSignFixture(t, `gitbox-release namespaces="gitbox-release" ssh-ed25519 AAAA`, true)
	os.WriteFile(filepath.Join(f.draft, ".draft"), []byte("false\n"), 0o644)
	out, err = f.sign(t, key)
	signRefused(t, out, err, "already published")
	os.WriteFile(filepath.Join(f.draft, ".draft"), []byte("true\n"), 0o644)

	if out, err := run(t, f.repo, f.env, "sh", "scripts/sign-release.sh", "v9.9.9", key); err == nil || !strings.Contains(out, "no tag v9.9.9") {
		t.Fatalf("unknown tag: %v %s", err, out)
	}

	// The installer for Windows is as much a part of it.
	ps := filepath.Join(f.draft, "install.ps1")
	b, _ := os.ReadFile(ps)
	os.WriteFile(ps, append(b, "# more\n"...), 0o644)
	out, err = f.sign(t, key)
	signRefused(t, out, err, "the draft's install.ps1 is not the one in v0.0.1")
	os.WriteFile(ps, b, 0o644)

	// An archive that is not what the tag builds, with a SHA256SUMS to
	// match, is refused by the rebuild.
	name := "gitbox-v0.0.1-linux-amd64.tar.gz"
	x := t.TempDir()
	must(t, x, nil, "tar", "-xzf", filepath.Join(f.draft, name))
	os.WriteFile(filepath.Join(x, "README.md"), []byte("changed\n"), 0o644)
	must(t, x, nil, "sh", "-c", "tar --owner=0 --group=0 -czf "+filepath.Join(f.draft, name)+" gitbox LICENSE README.md")
	must(t, f.draft, nil, "sh", "-c", "sha256sum gitbox-v0.0.1-*.tar.gz > SHA256SUMS")
	out, err = f.sign(t, key)
	signRefused(t, out, err, "README.md in "+name+" differs from the rebuild")

	// A file that does not match SHA256SUMS.
	os.WriteFile(filepath.Join(f.draft, name), []byte("junk"), 0o644)
	out, err = f.sign(t, key)
	signRefused(t, out, err, "do not match its SHA256SUMS")
}

func TestSignReleaseSigns(t *testing.T) {
	need(t, "ssh-keygen")
	dir := t.TempDir()
	keygen := func(name string) (string, string) {
		k := filepath.Join(dir, name)
		must(t, dir, nil, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", k)
		pub, _ := os.ReadFile(k + ".pub")
		p := strings.Fields(string(pub))
		return k, `gitbox-release namespaces="gitbox-release" ` + p[0] + " " + p[1]
	}
	key, signers := keygen("release")
	other, _ := keygen("other")
	f := newSignFixture(t, signers, false)

	out, err := f.sign(t, other)
	signRefused(t, out, err, "does not verify with the key in install.sh")
	if _, err := os.Stat(filepath.Join(f.draft, "SHA256SUMS.sig")); err == nil {
		t.Fatal("a signature by the wrong key was uploaded")
	}

	out = must(t, f.repo, f.env, "sh", "scripts/sign-release.sh", "v0.0.1", key)
	if !strings.Contains(out, "matches the rebuild") || !strings.Contains(out, "uploaded SHA256SUMS.sig") {
		t.Fatalf("sign:\n%s", out)
	}
	os.WriteFile(filepath.Join(dir, "allowed"), []byte(signers+"\n"), 0o600)
	sums, _ := os.Open(filepath.Join(f.draft, "SHA256SUMS"))
	defer sums.Close()
	c := exec.Command("ssh-keygen", "-Y", "verify", "-f", filepath.Join(dir, "allowed"), "-I", "gitbox-release",
		"-n", "gitbox-release", "-s", filepath.Join(f.draft, "SHA256SUMS.sig"))
	c.Stdin = sums
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("uploaded signature does not verify: %v %s", err, b)
	}
}

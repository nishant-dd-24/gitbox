//go:build !windows

package installer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const version = "v1.2.3"

// release is a fake GitHub release server, over TLS as the installer
// insists on HTTPS.
type release struct {
	t     *testing.T
	srv   *httptest.Server
	files map[string][]byte // path under /download/<version>/
	ca    string
}

func arch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "amd64"
}

func archiveName() string { return "gitbox-" + version + "-linux-" + arch() + ".tar.gz" }

// tarball builds a release archive whose gitbox prints report as its
// --version output. If link is set, gitbox is a symlink instead.
func tarball(t *testing.T, report string, link bool) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("#!/bin/sh\necho '" + report + "'\n")
	if link {
		tw.WriteHeader(&tar.Header{Name: "gitbox", Typeflag: tar.TypeSymlink, Linkname: "LICENSE", Mode: 0o777})
	} else {
		tw.WriteHeader(&tar.Header{Name: "gitbox", Mode: 0o755, Size: int64(len(body))})
		tw.Write(body)
	}
	lic := []byte("MIT\n")
	tw.WriteHeader(&tar.Header{Name: "LICENSE", Mode: 0o644, Size: int64(len(lic))})
	tw.Write(lic)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	return buf.Bytes()
}

func sums(files map[string][]byte, names ...string) []byte {
	var b strings.Builder
	for _, n := range names {
		h := sha256.Sum256(files[n])
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	return []byte(b.String())
}

func newRelease(t *testing.T) *release {
	r := &release{t: t, files: map[string][]byte{}}
	r.files[archiveName()] = tarball(t, "gitbox "+version+" (commit abc, go1, linux/"+arch()+")", false)
	r.files["SHA256SUMS"] = sums(r.files, archiveName())
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/api/latest" {
			fmt.Fprintf(w, "{\n  \"url\": \"x\",\n  \"tag_name\": \"%s\",\n  \"name\": \"x\"\n}\n", version)
			return
		}
		b, ok := r.files[strings.TrimPrefix(q.URL.Path, "/download/"+version+"/")]
		if !ok || !strings.HasPrefix(q.URL.Path, "/download/"+version+"/") {
			http.NotFound(w, q)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: r.srv.Certificate().Raw}), 0o600)
	r.ca = ca
	return r
}

// script is install.sh with the release location pointed at the fake
// server and, if signers is set, that release key. Nothing else changes.
func (r *release) script(signers string) string {
	b, err := os.ReadFile("../../install.sh")
	if err != nil {
		r.t.Fatal(err)
	}
	s := string(b)
	for old, new := range map[string]string{
		`BASE="https://github.com/$REPO/releases/download"`:        `BASE="` + r.srv.URL + `/download"`,
		`API="https://api.github.com/repos/$REPO/releases/latest"`: `API="` + r.srv.URL + `/api/latest"`,
		"SIGNERS=''": "SIGNERS='" + signers + "'",
	} {
		if strings.Count(s, old) != 1 {
			r.t.Fatalf("install.sh: %q not found once", old)
		}
		s = strings.Replace(s, old, new, 1)
	}
	p := filepath.Join(r.t.TempDir(), "install.sh")
	os.WriteFile(p, []byte(s), 0o700)
	return p
}

type result struct {
	code int
	out  string
	dir  string
}

// run runs the installer as a user whose uid is uid (by a stand-in for
// id(1), so the tests also run as root).
func (r *release) run(script, uid string, args ...string) result {
	home := r.t.TempDir()
	bin := filepath.Join(r.t.TempDir(), "bin")
	os.Mkdir(bin, 0o700)
	os.WriteFile(filepath.Join(bin, "id"), []byte("#!/bin/sh\necho "+uid+"\n"), 0o755)
	dir := filepath.Join(home, ".local", "bin")
	c := exec.Command("sh", append([]string{script}, args...)...)
	c.Env = []string{"PATH=" + bin + ":/usr/local/bin:/usr/bin:/bin", "HOME=" + home,
		"TMPDIR=" + r.t.TempDir(), "CURL_CA_BUNDLE=" + r.ca, "NO_PROXY=*"}
	out, err := c.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	return result{code, string(out), dir}
}

func (res result) installed() bool {
	_, err := os.Stat(filepath.Join(res.dir, "gitbox"))
	return err == nil
}

func needCurl(t *testing.T) { need(t, "curl") }

// need skips a test whose tool is missing, unless GITBOX_TEST_REQUIRE
// lists the tool (CI sets it), so CI cannot pass by skipping.
func need(t *testing.T, tool string) {
	t.Helper()
	if _, err := exec.LookPath(tool); err == nil {
		return
	}
	for _, r := range strings.Split(os.Getenv("GITBOX_TEST_REQUIRE"), ",") {
		if strings.TrimSpace(r) == tool {
			t.Fatalf("%s is required here (GITBOX_TEST_REQUIRE) but not installed", tool)
		}
	}
	t.Skip(tool + " not installed")
}

func refused(t *testing.T, res result, why string) {
	t.Helper()
	if res.code == 0 || res.installed() || !strings.Contains(res.out, why) || !strings.Contains(res.out, "nothing was installed") {
		t.Fatalf("want refusal %q: code %d installed %v\n%s", why, res.code, res.installed(), res.out)
	}
}

func TestShellcheck(t *testing.T) {
	need(t, "shellcheck")
	if out, err := exec.Command("shellcheck", "-s", "sh", "../../install.sh").CombinedOutput(); err != nil {
		t.Fatalf("shellcheck: %v\n%s", err, out)
	}
}

func TestShippedScriptHasNoOverrides(t *testing.T) {
	b, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`BASE="https://github.com/$REPO/releases/download"`, `REPO="nishant-dd-24/gitbox"`, "--proto '=https'"} {
		if !strings.Contains(s, want) {
			t.Errorf("install.sh lacks %q", want)
		}
	}
	// The release location comes from the script itself, never from the
	// environment.
	for _, bad := range []string{"GITBOX_BASE", "GITBOX_RELEASE", "${BASE:-", "${API:-", "${SIGNERS:-"} {
		if strings.Contains(s, bad) {
			t.Errorf("install.sh reads %q", bad)
		}
	}
}

func TestChecksumOnly(t *testing.T) {
	needCurl(t)
	r := newRelease(t)
	s := r.script("")
	refused(t, r.run(s, "1000", "--version", version), "no release key yet")
	res := r.run(s, "1000", "--version", version, "--no-signature")
	if res.code != 0 || !res.installed() || !strings.Contains(res.out, "signature: NOT CHECKED") || !strings.Contains(res.out, "checksum: matches") {
		t.Fatalf("install: %d\n%s", res.code, res.out)
	}
	if fi, _ := os.Stat(filepath.Join(res.dir, "gitbox")); fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if !strings.Contains(res.out, "is not on your PATH") {
		t.Fatalf("no PATH hint:\n%s", res.out)
	}
	// The latest release, from the API, when no version is given.
	if res := r.run(s, "1000", "--no-signature"); res.code != 0 || !res.installed() || !strings.Contains(res.out, version) {
		t.Fatalf("latest: %d\n%s", res.code, res.out)
	}
}

func TestRefusals(t *testing.T) {
	needCurl(t)
	r := newRelease(t)
	s := r.script("")
	refused(t, r.run(s, "0", "--version", version, "--no-signature"), "not root")
	refused(t, r.run(s, "1000", "--version", "v1.2.3/../x", "--no-signature"), "not a release version")
	refused(t, r.run(s, "1000", "--version", "v9.9.9", "--no-signature"), "cannot download")
	refused(t, r.run(s, "1000", "--version", version, "--no-signature", "--dir", "rel/dir"), "absolute path")

	good := r.files[archiveName()]
	r.files[archiveName()] = append(append([]byte{}, good...), 0)
	refused(t, r.run(s, "1000", "--version", version, "--no-signature"), "checksum of")

	r.files[archiveName()] = good
	r.files["SHA256SUMS"] = append(sums(r.files, archiveName()), sums(r.files, archiveName())...)
	refused(t, r.run(s, "1000", "--version", version, "--no-signature"), "exactly once")

	for name, tb := range map[string][]byte{
		"is not a regular file": tarball(t, "", true),
		"not " + version:        tarball(t, "gitbox v6.6.6 (commit x)", false),
	} {
		r.files[archiveName()] = tb
		r.files["SHA256SUMS"] = sums(r.files, archiveName())
		refused(t, r.run(s, "1000", "--version", version, "--no-signature"), name)
	}
}

func TestSignature(t *testing.T) {
	needCurl(t)
	need(t, "ssh-keygen")
	keygen := func(name string) (key, signer string) {
		key = filepath.Join(t.TempDir(), name)
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", key).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
		pub, _ := os.ReadFile(key + ".pub")
		f := strings.Fields(string(pub))
		return key, `gitbox-release namespaces="gitbox-release" ` + f[0] + " " + f[1]
	}
	sign := func(key, namespace string, data []byte) []byte {
		p := filepath.Join(t.TempDir(), "SHA256SUMS")
		os.WriteFile(p, data, 0o600)
		if out, err := exec.Command("ssh-keygen", "-Y", "sign", "-q", "-f", key, "-n", namespace, p).CombinedOutput(); err != nil {
			t.Fatalf("sign: %v %s", err, out)
		}
		b, _ := os.ReadFile(p + ".sig")
		return b
	}
	r := newRelease(t)
	key, signer := keygen("release")
	other, _ := keygen("other")
	s := r.script(signer)

	refused(t, r.run(s, "1000", "--version", version), "has no signature")
	refused(t, r.run(s, "1000", "--version", version, "--no-signature"), "--no-signature is refused")

	r.files["SHA256SUMS.sig"] = sign(other, "gitbox-release", r.files["SHA256SUMS"])
	refused(t, r.run(s, "1000", "--version", version), "NOT valid")
	r.files["SHA256SUMS.sig"] = sign(key, "file", r.files["SHA256SUMS"])
	refused(t, r.run(s, "1000", "--version", version), "NOT valid")

	r.files["SHA256SUMS.sig"] = sign(key, "gitbox-release", r.files["SHA256SUMS"])
	res := r.run(s, "1000", "--version", version)
	if res.code != 0 || !res.installed() || !strings.Contains(res.out, "signature on SHA256SUMS: valid") {
		t.Fatalf("signed install: %d\n%s", res.code, res.out)
	}

	// A changed archive with a SHA256SUMS to match is refused: the
	// signature no longer covers it.
	r.files[archiveName()] = tarball(t, "gitbox "+version+" (commit evil)", false)
	r.files["SHA256SUMS"] = sums(r.files, archiveName())
	refused(t, r.run(s, "1000", "--version", version), "NOT valid")
}

package installer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	version = "v1.2.3"
	archive = "gitbox-" + version + "-windows-amd64.tar.gz"
	// report comes before the words that a stand-in for gitbox.exe says.
	report = "\x00what gitbox --version says:\x00"
)

// TestMain is also the stand-in for gitbox.exe: a copy of this test program
// with its words at the end.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		self, _ := os.Executable()
		b, _ := os.ReadFile(self)
		_, says, _ := bytes.Cut(b[len(b)-200:], []byte(report))
		fmt.Println(string(says))
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == "stay" {
		os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// release is a stand-in for the project's GitHub releases.
type release struct {
	*testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	files  map[string][]byte
	signer string
	scheme string
	forMe  bool
}

func program(t *testing.T, says string) []byte {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	return append(append(b, make([]byte, 200)...), report+says...)
}

func tarball(t *testing.T, h tar.Header, body []byte) []byte {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	h.Size = int64(len(body))
	tw.WriteHeader(&h)
	tw.Write(body)
	lic := []byte("MIT\n")
	tw.WriteHeader(&tar.Header{Name: "LICENSE", Mode: 0o644, Size: int64(len(lic))})
	tw.Write(lic)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	return buf.Bytes()
}

func says(v string) string { return "gitbox " + v + " (commit abc, go1, windows/amd64)" }

func (r *release) offer(b []byte) {
	h := sha256.Sum256(b)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[archive], r.files["SHA256SUMS"] = b, []byte(hex.EncodeToString(h[:])+"  "+archive+"\n")
}

// newRelease skips a test where it may not install anything: Gitbox could
// be installed there already.
func newRelease(t *testing.T) *release {
	if os.Getenv("GITBOX_TEST_INSTALL") == "" {
		t.Skip("installs and removes Gitbox on this PC; set GITBOX_TEST_INSTALL=1 where that is wanted")
	}
	admin, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("IsUserAnAdmin").Call()
	r := &release{T: t, files: map[string][]byte{}, scheme: "http", forMe: admin == 0}
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Mode: 0o755}, program(t, says(version))))
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/api/latest" {
			fmt.Fprintf(w, `{"url": "x", "tag_name": %q, "name": "x"}`, version)
			return
		}
		name, ok := strings.CutPrefix(q.URL.Path, "/download/"+version+"/")
		r.mu.Lock()
		b := r.files[name]
		r.mu.Unlock()
		if !ok || b == nil {
			http.NotFound(w, q)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	for _, p := range []string{r.dir(), r.menu()} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s is there already", p)
		}
	}
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(r.dir(), "gitbox.exe")); err == nil {
			r.run("-Uninstall")
		}
	})
	return r
}

func (r *release) dir() string {
	if r.forMe {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Gitbox")
	}
	return `C:\Program Files\Gitbox`
}

func (r *release) menu() string {
	if r.forMe {
		return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Gitbox.lnk`)
	}
	return `C:\ProgramData\Microsoft\Windows\Start Menu\Programs\Gitbox.lnk`
}

func powershell(t *testing.T, args ...string) (int, string) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	c := exec.CommandContext(ctx, `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass"}, args...)...)
	out, err := c.CombinedOutput()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	return c.ProcessState.ExitCode(), strings.ReplaceAll(string(out), "\r\n", "\n")
}

// run runs install.ps1 with the release location pointed at the stand-in
// and r.signer as the release key. Nothing else changes.
func (r *release) run(args ...string) (int, string) {
	r.Helper()
	b, err := os.ReadFile("../../install.ps1")
	if err != nil {
		r.Fatal(err)
	}
	s := string(b)
	for old, new := range map[string]string{
		`$Base = "https://github.com/$Repo/releases/download"`:        `$Base = "` + r.srv.URL + `/download"`,
		`$Api = "https://api.github.com/repos/$Repo/releases/latest"`: `$Api = "` + r.srv.URL + `/api/latest"`,
		`$Scheme = 'https'`: `$Scheme = '` + r.scheme + `'`,
		"\n$Signers = ''":   "\n$Signers = '" + r.signer + "'",
	} {
		if strings.Count(s, old) != 1 {
			r.Fatalf("install.ps1: %q not found once", old)
		}
		s = strings.Replace(s, old, new, 1)
	}
	p := filepath.Join(r.TempDir(), "install.ps1")
	os.WriteFile(p, []byte(s), 0o600)
	if r.forMe {
		args = append(args, "-ForMe")
	}
	return powershell(r.T, append([]string{"-File", p}, args...)...)
}

// refused checks that nothing came of it.
func (r *release) refused(why string, args ...string) {
	r.Helper()
	code, out := r.run(args...)
	if code != 1 || !strings.Contains(strings.Join(strings.Fields(out), " "), why) || !strings.Contains(out, "nothing was installed") {
		r.Errorf("%q: want %q, got %d\n%s", args, why, code, out)
	}
	if _, err := os.Stat(r.dir()); err == nil {
		r.Errorf("%q left %s", args, r.dir())
	}
}

// path is the PATH of the machine or the user as the registry has it, and
// how it is kept there.
func (r *release) path() string {
	key := `HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	if r.forMe {
		key = `HKCU:\Environment`
	}
	_, out := powershell(r.T, "-Command", `$k = Get-Item '`+key+`'; $k.GetValueKind('Path'); $k.GetValue('Path', '', 'DoNotExpandEnvironmentNames')`)
	return strings.TrimSpace(out)
}

func TestInstallOnWindows(t *testing.T) {
	r := newRelease(t)
	before := r.path()
	r.refused("no release key yet")
	r.refused("not a release version: main", "-NoSignature", "-Version", "main")
	r.refused("cannot download gitbox-v9.9.9-windows-amd64.tar.gz", "-NoSignature", "-Version", "v9.9.9")
	r.refused("not a client ID", "-NoSignature", "-ClientId", "a b")
	r.scheme = "https"
	r.refused("not over HTTPS", "-NoSignature")
	r.scheme = "http"

	code, out := r.run("-NoSignature", "-ClientId", "Iv1.lab")
	if code != 0 || !strings.Contains(out, "installed "+r.dir()+`\gitbox.exe (`+says(version)+")") || !strings.Contains(out, "NOT CHECKED") || strings.Contains(out, "nobody can sign in") {
		t.Fatalf("install: %d\n%s", code, out)
	}
	config := filepath.Join(r.dir(), "config.json")
	if r.forMe {
		config = filepath.Join(os.Getenv("APPDATA"), "Gitbox", "config.json")
	}
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), `"client_id":  "Iv1.lab"`) {
		t.Errorf("settings: %s", b)
	}
	if got := strings.Count(r.path(), r.dir()); got != 1 || !strings.HasPrefix(r.path(), "ExpandString") {
		t.Errorf("PATH: %s", r.path())
	}
	if _, err := os.Stat(r.menu()); err != nil {
		t.Error(err)
	}
	if ents, _ := os.ReadDir(r.dir()); len(ents) != 3-map[bool]int{true: 1}[r.forMe] {
		t.Errorf("in the folder: %v", ents)
	}
	// Who may change it: administrators, and nobody else on this PC.
	if !r.forMe {
		_, acl := powershell(t, "-Command", `foreach ($f in 'gitbox.exe','config.json','install.ps1') { (Get-Acl "C:\Program Files\Gitbox\$f").Access | Where-Object { $_.FileSystemRights -band [Security.AccessControl.FileSystemRights]'Write,Delete,ChangePermissions,TakeOwnership' } | ForEach-Object { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } }`)
		for _, sid := range strings.Fields(acl) {
			if sid != "S-1-5-18" && sid != "S-1-5-32-544" && !strings.HasPrefix(sid, "S-1-5-80-") {
				t.Errorf("%s can change it", sid)
			}
		}
	}

	// An update keeps the settings, and does not start while Gitbox runs.
	os.WriteFile(config, []byte(`{"auth":{"client_id":"Iv1.lab","idle_sign_out":"5m"},"ui":{"experience":"expert"}}`), 0o600)
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Mode: 0o755}, program(t, says(version)+" again")))
	c := exec.Command(filepath.Join(r.dir(), "gitbox.exe"), "stay")
	in, _ := c.StdinPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-NoSignature"}, {"-Uninstall"}} {
		if code, out := r.run(args...); code != 1 || !strings.Contains(out, "Gitbox is open on this PC") {
			t.Errorf("%q while it runs: %d\n%s", args, code, out)
		}
	}
	in.Close()
	c.Wait()
	if code, out := r.run("-NoSignature"); code != 0 || !strings.Contains(out, "again)") || strings.Contains(out, "nobody can sign in") {
		t.Errorf("update: %d\n%s", code, out)
	}
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), `"experience":"expert"`) {
		t.Errorf("the settings after an update: %s", b)
	}
	if code, out := r.run("-NoSignature", "-ClientId", "Iv1.new"); code != 0 {
		t.Errorf("another client ID: %d\n%s", code, out)
	}
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), "Iv1.new") || !strings.Contains(string(b), "expert") || !strings.Contains(string(b), "5m") {
		t.Errorf("the settings with another client ID: %s", b)
	}
	if got := strings.Count(r.path(), r.dir()); got != 1 {
		t.Errorf("PATH after updates: %s", r.path())
	}
	// A release that does not work leaves the one that does.
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Mode: 0o755}, []byte("not a program")))
	if code, out := r.run("-NoSignature"); code != 1 || !strings.Contains(out, "does not run here") || !strings.Contains(out, "nothing was installed") {
		t.Errorf("a broken update: %d\n%s", code, out)
	}
	if out, err := exec.Command(filepath.Join(r.dir(), "gitbox.exe"), "--version").Output(); err != nil || !strings.Contains(string(out), "again") {
		t.Errorf("after a broken update: %s %v", out, err)
	}

	// The entry in Settings > Apps, as Windows runs it.
	hive := "HKLM"
	if r.forMe {
		hive = "HKCU"
	}
	_, line := powershell(t, "-Command", `(Get-ItemProperty '`+hive+`:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gitbox').QuietUninstallString`)
	if code, out := powershell(t, "-Command", "& "+strings.TrimSpace(line)+"; exit $LASTEXITCODE"); code != 0 || !strings.Contains(out, "Gitbox is removed.") {
		t.Fatalf("removal: %d\n%s", code, out)
	}
	for _, p := range []string{r.dir(), r.menu()} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	if after := r.path(); after != before {
		t.Errorf("PATH before %q, after %q", before, after)
	}
	if r.forMe {
		os.Remove(config)
	}
	if code, out := r.run("-Uninstall"); code != 1 || !strings.Contains(out, "Gitbox is not installed in") {
		t.Errorf("removed twice: %d\n%s", code, out)
	}
}

func TestInstallOnWindowsRefusesABadArchive(t *testing.T) {
	r := newRelease(t)
	good := r.files[archive]
	r.files[archive] = append(bytes.Clone(good), 0)
	r.refused("checksum of "+archive+" does not match", "-NoSignature")
	r.files[archive] = good
	sum := r.files["SHA256SUMS"]
	r.files["SHA256SUMS"] = append(bytes.Clone(sum), sum...)
	r.refused("does not list "+archive+" exactly once", "-NoSignature")
	r.files["SHA256SUMS"] = []byte("abc  " + archive + "\n")
	r.refused("malformed entry", "-NoSignature")
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Typeflag: tar.TypeDir, Mode: 0o755}, nil))
	r.refused("not a regular file", "-NoSignature")
	r.offer(tarball(t, tar.Header{Name: "other.exe", Mode: 0o755}, []byte("x")))
	r.refused("the archive has no gitbox.exe", "-NoSignature")
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Mode: 0o755}, program(t, says("v1.2.2"))))
	r.refused("not "+version, "-NoSignature")
	if !r.forMe {
		return
	}
	r.forMe = false
	if code, out := r.run("-NoSignature"); code != 1 || !strings.Contains(out, "this needs an administrator") {
		t.Errorf("without an administrator: %d\n%s", code, out)
	}
	r.forMe = true
}

func TestInstallOnWindowsChecksTheSignature(t *testing.T) {
	r := newRelease(t)
	const keygen = `C:\Windows\System32\OpenSSH\ssh-keygen.exe`
	dir := t.TempDir()
	key := func(name string) (string, string) {
		k := filepath.Join(dir, name)
		if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", k).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		pub, _ := os.ReadFile(k + ".pub")
		p := strings.Fields(string(pub))
		return k, `gitbox-release namespaces="gitbox-release" ` + p[0] + " " + p[1]
	}
	sign := func(key, namespace string) {
		p := filepath.Join(dir, "SHA256SUMS")
		os.Remove(p + ".sig")
		os.WriteFile(p, r.files["SHA256SUMS"], 0o600)
		if out, err := exec.Command(keygen, "-Y", "sign", "-q", "-f", key, "-n", namespace, p).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		r.files["SHA256SUMS.sig"], _ = os.ReadFile(p + ".sig")
	}
	release, signer := key("release")
	other, _ := key("other")
	r.signer = signer
	r.refused("has no signature")
	r.refused("-NoSignature is refused", "-NoSignature")
	sign(other, "gitbox-release")
	r.refused("NOT valid")
	sign(release, "file")
	r.refused("NOT valid")
	sign(release, "gitbox-release")
	if code, out := r.run("-Version", version); code != 0 || !strings.Contains(out, "signature on SHA256SUMS: valid") || !strings.Contains(out, "nobody can sign in to GitHub yet") {
		t.Errorf("signed: %d\n%s", code, out)
	}
	if code, out := r.run("-Uninstall"); code != 0 {
		t.Errorf("removal: %d\n%s", code, out)
	}
	// A changed archive with a SHA256SUMS to match: the signature no longer
	// covers it.
	r.offer(tarball(t, tar.Header{Name: "gitbox.exe", Mode: 0o755}, program(t, says(version)+" evil")))
	r.refused("NOT valid")
}

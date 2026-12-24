//go:build !windows

package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

func TestParseRecoverUpload(t *testing.T) {
	o, err := Parse([]string{"recover", "upload", "20261215T204734Z-09d55502", "--profile", "standard"})
	if err != nil || o.Recover.Action != "upload" || o.Recover.ID != "20261215T204734Z-09d55502" || o.Profile != "standard" {
		t.Fatalf("%+v %v", o, err)
	}
	for _, bad := range [][]string{
		{"recover", "upload"},
		{"recover", "show", "x", "--profile", "standard"},
		{"recover", "upload", "x", "--profile", "lax"},
		{"recover", "upload", "x", "--with", "y"},
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// The review names every file that goes and every one that does not,
// and only the exact snapshot id confirms.
func TestUploadReviewAndConfirm(t *testing.T) {
	_, base, m := recoverFixture(t)
	st, err := recovery.Open(filepath.Join(base, "state"), "hello")
	if err != nil {
		t.Fatal(err)
	}
	u, err := recovery.PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	showUpload(u, &out)
	for _, want := range []string{"gitbox/recovery/1a2b3c4d5e6f7089/" + m.ID, "parent   none", "src/main.go",
		".env: sensitive: never uploaded", "Everyone who can read octo/hello", "Gitbox never merges it"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("review lacks %q:\n%s", want, out.String())
		}
	}
	for answer, ok := range map[string]bool{m.ID + "\n": true, m.ID: true, "yes\n": false, "": false, " " + m.ID + "x\n": false} {
		if got := confirmUpload(u, Env{Stdin: strings.NewReader(answer), Stdout: &bytes.Buffer{}}); got != ok {
			t.Errorf("answer %q: %v", answer, got)
		}
	}
}

// A snapshot that cannot be uploaded is refused before anything is asked.
func TestUploadRefusedBeforeAsking(t *testing.T) {
	cfg, _, m := recoverFixture(t)
	for _, id := range []string{m.ID, "20991231T000000Z-00000000"} {
		code, out, errs := runIn(t, m.ID+"\n", "recover", "upload", id, "--config", cfg)
		if code == ExitOK || strings.Contains(out, "Type the snapshot id") {
			t.Fatalf("%s: code %d\n%s\n%s", id, code, out, errs)
		}
	}
}

// A Trusted Mode snapshot goes to the GitHub repository the user
// confirmed for its folder, and is refused, before anything is asked,
// for a folder with no GitHub repository or one Gitbox no longer knows.
func TestUploadTargetTrusted(t *testing.T) {
	cfg, base, _ := recoverFixture(t)
	state := filepath.Join(base, "state")
	reg := fmt.Sprintf(`{"repos":[{"path":"/x/repo","dev":1,"ino":2,"uid":%d,"github":"octo/hello","opened":"2026-12-16T00:00:00Z"},`+
		`{"path":"/x/local","dev":1,"ino":3,"uid":%[1]d,"github":"","opened":"2026-12-16T00:00:00Z"}]}`, os.Getuid())
	if err := os.WriteFile(filepath.Join(state, trusted.RegistryFile), []byte(reg), 0o600); err != nil {
		t.Fatal(err)
	}
	key := func(ino uint64, path string) string {
		return recovery.TrustedPrefix + recovery.TrustedKey(1, ino, path)
	}
	u := &recovery.Upload{Repo: "/x/repo", Snapshot: "S"}
	if err := uploadTarget(state, key(2, "/x/repo"), u); err != nil || u.Repo != "octo/hello" {
		t.Fatalf("registered: %q %v", u.Repo, err)
	}
	for _, c := range []struct{ key, want string }{
		{key(3, "/x/local"), "has no GitHub repository"},
		{key(9, "/x/gone"), "no longer knows"},
	} {
		u := &recovery.Upload{Repo: "/x/whatever", Snapshot: "S"}
		if err := uploadTarget(state, c.key, u); err == nil || !strings.Contains(err.Error(), c.want) || u.Repo != "/x/whatever" {
			t.Errorf("%s: %q %v", c.key, u.Repo, err)
		}
	}
	if u := (&recovery.Upload{Repo: "octo/hello"}); uploadTarget(state, "hello", u) != nil || u.Repo != "octo/hello" {
		t.Error("a workspace's snapshot was changed")
	}

	// Through the command: a copy of the local-only folder is refused
	// before the review or the question.
	native := filepath.Join(base, "native")
	os.MkdirAll(native, 0o700)
	os.WriteFile(filepath.Join(native, "notes.txt"), []byte("mine\n"), 0o644)
	st, err := recovery.OpenTrusted(state, recovery.TrustedKey(1, 3, "/x/local"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := recovery.Capture(st, native, []string{"notes.txt"}, recovery.CaptureOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency = "/x/local", "1a2b3c4d5e6f7089", recovery.ReasonSessionEnd, recovery.Complete
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runIn(t, m.ID+"\n", "recover", "upload", m.ID, "--config", cfg)
	if code == ExitOK || strings.Contains(out, "Type the snapshot id") || !strings.Contains(errs, "has no GitHub repository") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
}

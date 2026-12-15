package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/recovery"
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

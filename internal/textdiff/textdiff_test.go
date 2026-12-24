package textdiff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedSmall(t *testing.T) {
	got, ok := Unified([]byte("a\nb\nc\n"), []byte("a\nB\nc\nd\n"), 3)
	want := "@@ -1,3 +1,4 @@\n a\n-b\n+B\n c\n+d\n"
	if !ok || strings.Join(got, "") != want {
		t.Fatalf("got %q", strings.Join(got, ""))
	}
	if got, ok := Unified([]byte("same\n"), []byte("same\n"), 3); !ok || len(got) != 0 {
		t.Fatalf("same: %q", got)
	}
	if _, ok := Unified([]byte("a\x00"), []byte("a"), 3); ok {
		t.Fatal("binary accepted")
	}
	if _, ok := Unified([]byte{0xff}, []byte("a"), 3); ok {
		t.Fatal("invalid UTF-8 accepted")
	}
	got, _ = Unified([]byte("x"), []byte("y"), 3)
	if strings.Join(got, "") != "@@ -1 +1 @@\n-x\n\\ No newline at end of file\n+y\n\\ No newline at end of file\n" {
		t.Fatalf("no newline: %q", strings.Join(got, ""))
	}
	got, _ = Unified(nil, []byte("new\n"), 3)
	if strings.Join(got, "") != "@@ -0,0 +1 @@\n+new\n" {
		t.Fatalf("from empty: %q", strings.Join(got, ""))
	}
	big := strings.Repeat("x\n", 3000)
	if _, ok := Unified([]byte(big), []byte(big+"y\n"), 3); ok {
		t.Fatal("too large accepted")
	}
}

// The output is a patch that GNU patch applies exactly, for texts with
// changes far apart, close together, at the ends and without a final
// newline.
func TestUnifiedAppliesWithPatch(t *testing.T) {
	if _, err := exec.LookPath("patch"); err != nil {
		t.Skip("patch not installed")
	}
	var a, b []string
	for i := 0; i < 60; i++ {
		a = append(a, "line "+string(rune('A'+i%26))+"\n")
	}
	b = append(b, "new first\n")
	b = append(b, a[1:10]...)
	b = append(b, "inserted\n")
	b = append(b, a[10:13]...)
	b = append(b, a[15:40]...)
	b = append(b, "changed\n")
	b = append(b, a[41:]...)
	b = append(b, "tail without newline")
	for _, ctx := range []int{0, 1, 3} {
		lines, ok := Unified([]byte(strings.Join(a, "")), []byte(strings.Join(b, "")), ctx)
		if !ok {
			t.Fatal("not ok")
		}
		dir := t.TempDir()
		f := filepath.Join(dir, "f")
		os.WriteFile(f, []byte(strings.Join(a, "")), 0o600)
		p := "--- f\n+++ f\n" + strings.Join(lines, "")
		// --binary: some builds for Windows write CRLF otherwise.
		c := exec.Command("patch", "-s", "--binary", "--no-backup-if-mismatch", f)
		c.Stdin = strings.NewReader(p)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("context %d: patch: %v %s\n%s", ctx, err, out, p)
		}
		got, _ := os.ReadFile(f)
		if string(got) != strings.Join(b, "") {
			t.Fatalf("context %d: patched text differs: %q\n%s", ctx, got, p)
		}
	}
}

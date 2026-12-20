package recovery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Names that are not UTF-8. The first two are the same once every bad
// byte is replaced with U+FFFD, and the third is what they would become.
var oddNames = []string{"caf\xe9.txt", "caf\xe8.txt", "caf\uFFFD.txt", "d\xff/in\xc3side.txt", "caf\u00e9.txt"}

func TestNameJSON(t *testing.T) {
	for _, s := range append([]string{"", "a.txt", "<&>\u2028", "\x01\x7f\\\"", "\xff"}, oddNames...) {
		b, err := json.Marshal(jsonName(s))
		if err != nil {
			t.Fatal(err)
		}
		var got jsonName
		if err := json.Unmarshal(b, &got); err != nil || string(got) != s {
			t.Errorf("%q came back as %q from %s (%v)", s, got, b, err)
		}
	}
	// An ordinary name is a plain string, as in every manifest so far.
	if b, _ := json.Marshal(jsonName("a.txt")); string(b) != `"a.txt"` {
		t.Errorf("a.txt is written as %s", b)
	}
	for _, bad := range []string{
		`{"base64":"` + base64.StdEncoding.EncodeToString([]byte("a.txt")) + `"}`, // text has one form only
		`{"base64":"not base64"}`, `{"base64":""}`, `{}`, `{"base64":"/w==","x":1}`, `["a"]`, `1`,
	} {
		var n jsonName
		if err := json.Unmarshal([]byte(bad), &n); err == nil {
			t.Errorf("%s accepted as %q", bad, n)
		}
	}
}

// A file name that is not UTF-8 must not cost the user the snapshot: every
// file in it comes back, under its exact name.
func TestRestoreNamesNotUTF8(t *testing.T) {
	ws := t.TempDir()
	want := map[string]string{"work.txt": "unsaved work"}
	for _, p := range oddNames {
		want[p] = "contents of " + p
	}
	var list []string
	for p, data := range want {
		f := filepath.Join(ws, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Skipf("this filesystem refuses the name %q: %v", p, err)
		}
		if err := os.WriteFile(f, []byte(data), 0o600); err != nil {
			t.Skipf("this filesystem refuses the name %q: %v", p, err)
		}
		list = append(list, p)
	}
	const link, target = "l\xfenk", "to\xfd"
	if err := os.Symlink(target, filepath.Join(ws, link)); err != nil {
		t.Fatal(err)
	}
	list = append(list, link)

	// One of them never holds still, so it is in Changing too.
	afterCopy = func(p string) {
		if p == oddNames[0] {
			f, err := os.OpenFile(filepath.Join(ws, p), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			f.WriteString("+")
			f.Close()
		}
	}
	defer func() { afterCopy = nil }()
	want[oddNames[0]] += strings.Repeat("+", copyAttempts-1)

	s := newStore(t)
	m, err := Capture(s, ws, list, CaptureOptions{Recheck: true})
	if err != nil {
		t.Fatal(err)
	}
	m.Repo, m.Session, m.Reason, m.Consistency = "/home/ada/app", sess, ReasonBeforeGitOp, Complete
	if err := s.Commit(m); err != nil {
		t.Fatal(err)
	}

	got, err := s.Load(sess, m.ID)
	if err != nil {
		t.Fatalf("the snapshot cannot be read back: %v", err)
	}
	if !reflect.DeepEqual(got.Files, m.Files) || !reflect.DeepEqual(got.Changing, []string{oddNames[0]}) {
		t.Fatalf("read back %+v, changing %q; want %+v", got.Files, got.Changing, m.Files)
	}
	all, err := s.List()
	if err != nil || len(all) != 1 || all[0].Status != StatusOK {
		t.Fatalf("listing: %+v %v", all, err)
	}
	if _, err := s.GC(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err := s.Restore(got, dest); err != nil {
		t.Fatal(err)
	}
	for p, data := range want {
		if b, err := os.ReadFile(filepath.Join(dest, p)); err != nil || string(b) != data {
			t.Errorf("%q: %q %v, want %q", p, b, err, data)
		}
	}
	if l, err := os.Readlink(filepath.Join(dest, link)); err != nil || l != target {
		t.Errorf("link %q: %q %v", link, l, err)
	}
	if ents, _ := os.ReadDir(dest); len(ents) != 7 { // 5 files, 1 directory, 1 link
		t.Errorf("restored %d entries: %v", len(ents), ents)
	}

	// The digest still covers the name's bytes.
	mp := filepath.Join(s.Dir(), sess, m.ID, "manifest.json")
	b, err := os.ReadFile(mp)
	if err != nil {
		t.Fatal(err)
	}
	enc := func(s string) []byte { return []byte(base64.StdEncoding.EncodeToString([]byte(s))) }
	edited := bytes.ReplaceAll(b, enc(oddNames[0]), enc("caf\xea.txt"))
	if bytes.Equal(b, edited) {
		t.Fatalf("the name is not in the manifest as base64:\n%s", b)
	}
	if err := os.WriteFile(mp, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(sess, m.ID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("a changed name was accepted: %v", err)
	}
}

// An upload keeps such names too: git builds the planned tree from them.
func TestPushNamesNotUTF8(t *testing.T) {
	st, m, remote := uploadFixture(t)
	h, n := put(t, st, "odd")
	for _, p := range oddNames {
		m.Files = append(m.Files, Entry{Path: p, Type: "file", Mode: 0o644, Size: n, Blob: h})
	}
	m.ID = ""
	if err := st.Commit(m); err != nil {
		t.Fatal(err)
	}
	m, err := st.Load(m.Session, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	u, err := PlanUpload(st, m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "upload")
	if err := u.Stage(st, dir); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code, err := push(remote, dir, t.TempDir(), &out); code != PushDone || err != nil {
		t.Fatalf("push: %d %v\n%s", code, err, out.String())
	}
	names := "\x00" + runGit(t, strings.TrimPrefix(remote, "file://"), "ls-tree", "-r", "-z", "--name-only", u.Ref)
	for _, p := range oddNames {
		if !strings.Contains(names, "\x00"+p+"\x00") {
			t.Errorf("%q is not in the pushed commit: %q", p, names)
		}
	}
}

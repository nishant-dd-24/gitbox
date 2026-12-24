package gitop

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBackupMessage(t *testing.T) {
	id, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	b := &Backup{Account: 4711, Login: "octo-student", Branch: "feature/größe", Head: id, Others: map[string]string{"login": other, "a/b": id},
		Unsaved: []string{"Site.css", "Neue Seite.aspx"}, Left: map[string]string{`odd "name": x.env`: "it looks like it holds a secret", "big.zip": "it is larger than 50 MB"}}
	at := time.Date(2026, 12, 24, 14, 32, 0, 0, time.FixedZone("IST", 19800))
	msg := b.Message(at)
	if !strings.HasPrefix(msg, "Automatic backup of octo-student's work [skip ci]\n\n") || !strings.Contains(msg, "24 December 2026 at 14:32 (UTC+05:30)") {
		t.Errorf("the message is\n%s", msg)
	}
	got, ok := ParseBackup(msg)
	b.Unsaved = []string{"Neue Seite.aspx", "Site.css"} // by name
	if !ok || !reflect.DeepEqual(got, b) {
		t.Errorf("read as %+v, want %+v", got, b)
	}

	// Names that try to say something else stay names.
	b = &Backup{Account: 1, Login: "x", Left: map[string]string{"a\nGitbox-Head: " + id: "why\nGitbox-Account: 2 y"}}
	if got, ok = ParseBackup(b.Message(at)); !ok || got.Head != "" || got.Account != 1 || got.Left["a\nGitbox-Head: "+id] == "" {
		t.Errorf("a name with lines in it: %+v", got)
	}
	// Many names are cut, many branches are not.
	b = &Backup{Account: 1, Login: "x", Others: map[string]string{}}
	for i := range 200 {
		b.Unsaved = append(b.Unsaved, fmt.Sprintf("f%d", i))
		b.Others[fmt.Sprintf("b%d", i)] = id
	}
	if got, ok = ParseBackup(b.Message(at)); !ok || len(got.Unsaved) != mostNamed || len(got.Others) != 200 {
		t.Errorf("%d names, %d branches", len(got.Unsaved), len(got.Others))
	}

	for name, m := range map[string]string{"empty": "", "a checkpoint": "New title\n\nGitbox-Account: 1 x\n",
		"no account":   "x\n\nGitbox-Backup: 1\nGitbox-Branch: main\n",
		"a bad head":   "x\n\nGitbox-Backup: 1\nGitbox-Account: 1 x\nGitbox-Head: --all\n",
		"a bad branch": "x\n\nGitbox-Backup: 1\nGitbox-Account: 1 x\nGitbox-Branch: ../x\n",
		"a bad other":  "x\n\nGitbox-Backup: 1\nGitbox-Account: 1 x\nGitbox-Other: " + id + " -x\n",
		"a bad name":   "x\n\nGitbox-Backup: 1\nGitbox-Account: 1 x\nGitbox-Unsaved: x\"\n"} {
		if got, ok := ParseBackup(m); ok {
			t.Errorf("%s counts as a backup: %+v", name, got)
		}
	}
}

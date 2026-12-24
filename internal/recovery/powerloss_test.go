package recovery

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
)

// TestPowerLoss is run by hand, in a virtual machine whose power is cut:
//
//	GITBOX_POWERLOSS=write  saves snapshots in GITBOX_POWERLOSS_DIR until
//	                        it is killed, naming each once it is saved
//	GITBOX_POWERLOSS=check  after the restart, reads those names on its
//	                        standard input: every one must be whole
//
// Beside each snapshot the writer makes a file and does not wait for the
// disk. If none of those is missing afterwards, the power was cut too
// gently for the test to show anything.
func TestPowerLoss(t *testing.T) {
	dir := os.Getenv("GITBOX_POWERLOSS_DIR")
	state, plain := filepath.Join(dir, "state"), filepath.Join(dir, "plain")
	switch os.Getenv("GITBOX_POWERLOSS") {
	default:
		t.Skip("run by hand")
	case "write":
		if err := fsafe.MkdirAll(plain); err != nil {
			t.Fatal(err)
		}
		s, err := Open(state, "hello")
		if err != nil {
			t.Fatal(err)
		}
		j, err := OpenJournal(state, sess)
		if err != nil {
			t.Fatal(err)
		}
		ws := t.TempDir()
		for i := 0; ; i++ {
			body := strings.Repeat(fmt.Sprintf("line of version %d\n", i), 200)
			write(t, filepath.Join(ws, "Default.aspx.cs"), body, 0o644)
			write(t, filepath.Join(ws, "Sub", fmt.Sprint(i, ".txt")), body, 0o644)
			m, err := Capture(s, ws, []string{"Default.aspx.cs", fmt.Sprintf("Sub/%d.txt", i)}, CaptureOptions{})
			if err != nil {
				t.Fatal(err)
			}
			m.Session, m.Reason, m.Consistency = sess, ReasonPeriodic, Complete
			if err := s.Commit(m); err != nil {
				t.Fatal(err)
			}
			if err := j.Append(Record{Type: JournalSnapshot, Snapshot: m.ID}); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(plain, m.ID), []byte(body), 0o600)
			fmt.Printf("saved %s\n", m.ID)
		}
	case "check":
		s, err := Open(state, "hello")
		if err != nil {
			t.Fatal(err)
		}
		js, err := ScanJournals(state)
		if err != nil || len(js) != 1 {
			t.Fatalf("journals: %+v %v", js, err)
		}
		inJournal := map[string]bool{}
		for _, id := range js[0].Snapshots {
			inJournal[id] = true
		}
		n, lost := 0, 0
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			id, ok := strings.CutPrefix(strings.TrimSpace(in.Text()), "saved ")
			if !ok {
				continue
			}
			n++
			m, err := s.Load(sess, id)
			if err == nil {
				err = s.Verify(m)
			}
			if err != nil {
				t.Errorf("%s was saved: %v", id, err)
			}
			if !inJournal[id] {
				t.Errorf("%s is not in the journal", id)
			}
			if fi, err := os.Stat(filepath.Join(plain, id)); err != nil || fi.Size() == 0 {
				lost++
			} else if b, _ := os.ReadFile(filepath.Join(plain, id)); strings.HasPrefix(string(b), "\x00") {
				lost++
			}
		}
		if n == 0 {
			t.Fatal("no names on the standard input")
		}
		t.Logf("%d snapshots, all of them named before the power was cut; of the files beside them %d were lost (checked %s)", n, lost, time.Now().Format(time.DateTime))
	}
}

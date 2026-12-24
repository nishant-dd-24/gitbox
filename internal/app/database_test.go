package app

import (
	"strings"
	"testing"
	"time"
)

func TestDatabaseWords(t *testing.T) {
	d := Database{Path: "Web/App_Data/School.mdf", Copy: "Web/App_Data/School.bak", Here: true}
	if w := d.Words(); !strings.Contains(w, "School.mdf is only on this PC") || d.Do() != "Copy it to School.bak" || !strings.HasPrefix(d.Did(), "School.bak has the database") {
		t.Errorf("no copy: %q, %q, %q", w, d.Do(), d.Did())
	}
	d.Copied = time.Date(2026, 12, 24, 14, 5, 0, 0, time.Local)
	if w := d.Words(); !strings.HasSuffix(w, "Its copy School.bak has it as it was on 24 Dec, 14:05.") || d.Do() != "Copy it again" {
		t.Errorf("a copy: %q, %q", w, d.Do())
	}
	d.Here = false
	if w := d.Words(); w != "School.bak is the copy of a database, and School.mdf is not on this PC." || d.Do() != "Make School.mdf from it" || d.Did() != "School.mdf is made from School.bak, in Web/App_Data." {
		t.Errorf("only the copy: %q, %q, %q", w, d.Do(), d.Did())
	}
}

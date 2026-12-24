package recovery

import "testing"

func kinds(cs []Change) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Path] = c.Kind
	}
	return out
}

func TestCompareSnapshots(t *testing.T) {
	a := &Manifest{Files: []Entry{
		{Path: "a", Type: "file", Blob: "1", Mode: 0o644},
		{Path: "b", Type: "file", Blob: "2", Mode: 0o644},
		{Path: "c", Type: "file", Blob: "3", Mode: 0o644},
		{Path: "l", Type: "symlink", Link: "a"},
	}}
	b := &Manifest{Files: []Entry{
		{Path: "a", Type: "file", Blob: "1", Mode: 0o644},
		{Path: "b", Type: "file", Blob: "9", Mode: 0o644},
		{Path: "d", Type: "file", Blob: "4", Mode: 0o600},
		{Path: "l", Type: "file", Blob: "5", Mode: 0o644},
	}}
	got := kinds(CompareSnapshots(a, b))
	want := map[string]string{"a": Same, "b": Changed, "c": Missing, "d": Added, "l": TypeDiff}
	for p, k := range want {
		if got[p] != k {
			t.Errorf("%s: %s, want %s", p, got[p], k)
		}
	}
}

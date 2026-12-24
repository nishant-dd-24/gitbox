//go:build !windows && (amd64 || arm64)

package sysfilter

import "testing"

func checkTable(t *testing.T, tb table, known map[string]uint32) {
	t.Helper()
	byName := map[string]uint32{}
	for _, m := range []map[uint32]string{tb.deny, tb.debug, tb.enosys} {
		for nr, name := range m {
			if _, dup := byName[name]; dup {
				t.Errorf("%s listed twice", name)
			}
			byName[name] = nr
		}
	}
	for name, want := range known {
		if got, ok := byName[name]; !ok || got != want {
			t.Errorf("%s: table %d, syscall package %d", name, got, want)
		}
	}
}

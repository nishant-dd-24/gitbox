package sandboxinit

import (
	"reflect"
	"testing"
)

func TestArgsRoundTrip(t *testing.T) {
	a := Args("/run/gitbox/gitbox", 1024, []string{"/tmp", "/run"}, []string{"/bin/bash", "-l", "--", "-x"})
	if a[0] != "/run/gitbox/gitbox" || a[1] != "__init" {
		t.Fatal(a)
	}
	o, err := ParseArgs(a[2:])
	if err != nil {
		t.Fatal(err)
	}
	want := &Options{NoFile: 1024, Tmpfs: []string{"/tmp", "/run"}, Helper: "/run/gitbox/gitbox", Command: []string{"/bin/bash", "-l", "--", "-x"}}
	if !reflect.DeepEqual(o, want) {
		t.Fatalf("%+v", o)
	}
}

func TestParseArgsRejects(t *testing.T) {
	for _, a := range [][]string{
		{"--helper", "/h", "--", "sh"},
		{"--nofile", "1024", "--", "sh"},
		{"--nofile", "1024", "--helper", "/h"},
		{"--nofile", "x", "--helper", "/h", "--", "sh"},
		{"--bogus", "--", "sh"},
	} {
		if _, err := ParseArgs(a); err == nil {
			t.Errorf("%q accepted", a)
		}
	}
}

//go:build !windows

package sandboxinit

import (
	"reflect"
	"testing"
)

func TestArgsRoundTrip(t *testing.T) {
	a := Args("/run/gitbox/gitbox", 1024, true, []string{"/tmp", "/run"}, []string{"127.0.0.1:3128=/run/gitbox/egress.sock"}, []string{"/bin/bash", "-l", "--", "-x"})
	if a[0] != "/run/gitbox/gitbox" || a[1] != "__init" {
		t.Fatal(a)
	}
	o, err := ParseArgs(a[2:])
	if err != nil {
		t.Fatal(err)
	}
	want := &Options{NoFile: 1024, PTY: true, Tmpfs: []string{"/tmp", "/run"}, Helper: "/run/gitbox/gitbox", Forward: []string{"127.0.0.1:3128=/run/gitbox/egress.sock"}, Command: []string{"/bin/bash", "-l", "--", "-x"}}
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
		{"--nofile", "1024", "--helper", "/h", "--forward", "0.0.0.0:80=/s", "--", "sh"},
	} {
		if _, err := ParseArgs(a); err == nil {
			t.Errorf("%q accepted", a)
		}
	}
}

func TestArgsForDebugging(t *testing.T) {
	for _, dbg := range []bool{false, true} {
		in := Options{NoFile: 512, Helper: "/h", Debugging: dbg, Command: []string{"/bin/sh"}}
		o, err := ParseArgs(ArgsFor("/h", in)[2:])
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*o, in) {
			t.Errorf("debugging %v: %+v", dbg, o)
		}
	}
}

func TestArgsForControl(t *testing.T) {
	in := Options{NoFile: 512, Helper: "/run/gitbox/gitbox", Control: "/run/gitbox/ctl", EnvFile: "/run/gitbox/env", Command: []string{"/bin/sh"}}
	a := ArgsFor("/run/gitbox/gitbox", in)
	o, err := ParseArgs(a[2:])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*o, in) {
		t.Fatalf("%+v", o)
	}
	for _, bad := range [][]string{
		{"--nofile", "1", "--helper", "/h", "--control", "ctl", "--", "sh"},
		{"--nofile", "1", "--helper", "/h", "--env", "env.json", "--", "sh"},
	} {
		if _, err := ParseArgs(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseEnv(t *testing.T) {
	env, err := parseEnv([]byte(`{"HOME":"/workspace","PATH":"/usr/bin:/bin"}`))
	if err != nil || env["HOME"] != "/workspace" || len(env) != 2 {
		t.Fatal(env, err)
	}
	for _, bad := range []string{`{}`, `[]`, `{"A=B":"x"}`, `{"":"x"}`, `{"A\u0000":"x"}`, `{"A":"x\u0000"}`, `{"A":1}`} {
		if _, err := parseEnv([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

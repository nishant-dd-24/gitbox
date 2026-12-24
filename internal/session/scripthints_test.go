//go:build !windows

package session

import (
	"bytes"
	"strings"
	"testing"
)

func TestScriptHints(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want bool
	}{
		{"Error: Could not locate the bindings file. Tried:\n", true},
		{"Error: Cannot find module '/w/node_modules/bcrypt/lib/binding/napi-v3/bcrypt_lib.node'\r\n", true},
		{"Error: Cannot find module '../build/Release/sqlite3'\n", true},
		{"\x1b[31mError: @prisma/client did not initialize yet.\x1b[0m Please run \"prisma generate\" and try to import it again.\n", true},
		{"Error: Could not find Chrome (ver. 131.0.6778.204). This can occur if\n", true},
		{"Error: Electron failed to install correctly, please delete node_modules/electron and try installing again\n", true},
		{"No version of Cypress is installed in: /root/.cache/Cypress\n", true},
		{"Error: Missing binding /w/node_modules/node-sass/vendor/linux-x64-115/binding.node\n", true},
		{"➤ YN0004: │ esbuild@npm:0.19.0 lists build scripts, but its build has been explicitly disabled through configuration.\n", true},
		// Ordinary failures that say nothing about a skipped script.
		{"Error: Cannot find module 'react'\n", false},
		{"gyp ERR! build error\n", false},
		{"npm ERR! code ELIFECYCLE\n", false},
		{"could not find chrome\n", false},
		{"Cannot find module './x.node'", false}, // no line end yet
	} {
		h := &scriptHints{}
		w := h.watch()
		// Byte by byte too: a sign split across writes still counts.
		for i := 0; i < len(tc.out); i++ {
			w.Write([]byte{tc.out[i]})
		}
		if got := h.seen() != ""; got != tc.want {
			t.Errorf("%q: seen %v, want %v", tc.out, got, tc.want)
		}
	}

	// Two streams never mix into one line.
	h := &scriptHints{}
	a, b := h.watch(), h.watch()
	a.Write([]byte("Error: Cannot find module "))
	b.Write([]byte("x.node'\n"))
	a.Write([]byte("'react'\n"))
	if h.seen() != "" {
		t.Errorf("streams mixed: %q", h.seen())
	}
	// A very long line is cut, not grown without bound.
	h.watch().Write(bytes.Repeat([]byte("x"), 10*maxHintLine))

	var nilHints *scriptHints
	nilHints.watch().Write([]byte("Could not locate the bindings file\n"))
	if nilHints.seen() != "" {
		t.Error("nil hints saw something")
	}
}

func TestScriptHintsExplain(t *testing.T) {
	var out bytes.Buffer
	h := &scriptHints{}
	h.explain(&out, "octo/x", false)
	if out.Len() != 0 {
		t.Fatalf("explained with nothing seen: %q", out.String())
	}
	h.watch().Write([]byte("Error: Could not locate the bindings file.\n"))
	h.explain(&out, "octo/x", false)
	for _, want := range []string{"did not run: the strict profile turns them off", "gitbox --install-scripts octo/x\n", "own code"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	out.Reset()
	h.explain(&out, "", true)
	if !strings.Contains(out.String(), "--no-install-scripts turned them off") || !strings.Contains(out.String(), "gitbox --install-scripts\n") {
		t.Errorf("default workspace, by flag:\n%s", out.String())
	}
}

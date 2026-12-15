package textsafe

import "strings"

// Hostile is a set of strings, kept for tests, an attacker in the sandbox can put in a
// branch name, file name, commit message or error. Other packages' tests
// feed them through their render paths.
var Hostile = []string{
	"\x1b[2J\x1b[Hfake prompt $ ",                          // clear screen and home
	"\x1b]0;owned\x07",                                     // window title (OSC)
	"\x1b]52;c;ZWNobyBwd25lZA==\x07",                       // clipboard write (OSC 52)
	"\x1b]8;;https://evil.example\x1b\\link\x1b]8;;\x1b\\", // hyperlink
	"\x9b31m C1 CSI",                                       // 8-bit CSI
	"\xc2\x9b31m UTF-8 C1 CSI",                             // C1 encoded in UTF-8
	"line\rOVERWRITE",                                      // carriage return
	"a\x08\x08\x08b",                                       // backspaces
	"ok\n12:00:00 INFO  forged log line",                   // newline injection
	"main\u202egnp.exe",                                    // right-to-left override
	"x\u2066y\u2069z\u200bw\ufeff",                         // isolates, zero width, BOM
	"\xff\xfe invalid utf-8 \xc3",                          // invalid UTF-8
	"\x00nul\x7fdel",                                       // NUL and DEL
	strings.Repeat("A", 100000),                            // very long
}

// HasControl reports whether s holds a character that a terminal acts
// on, other than newline and tab: what Line and Text never return. It is
// for tests of render paths.
func HasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' && r != '\n' || r == 0x7f || r >= 0x80 && r <= 0x9f || marked(r) {
			return true
		}
	}
	return false
}

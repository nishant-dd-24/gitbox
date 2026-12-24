package textsafe

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func hasControl(s string, allowNewline bool) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' && !(allowNewline && r == '\n') || r == 0x7f || r >= 0x80 && r <= 0x9f || marked(r) {
			return true
		}
	}
	return false
}

func TestHostileStrings(t *testing.T) {
	for _, h := range Hostile {
		l := Line(h, 0)
		if hasControl(l, false) || !utf8.ValidString(l) || !Safe(l) {
			t.Errorf("Line(%q) = %q", h, l)
		}
		if utf8.RuneCountInString(l) > MaxLine+40 {
			t.Errorf("Line not capped: %d runes", utf8.RuneCountInString(l))
		}
		x := Text(h, 0, "  ")
		if hasControl(x, true) || !utf8.ValidString(x) {
			t.Errorf("Text(%q) = %q", h, x)
		}
		for i, line := range strings.Split(x, "\n") {
			if i > 0 && !strings.HasPrefix(line, "  ") {
				t.Errorf("Text line %d not indented: %q", i, line)
			}
		}
		// A newline and length are only hostile in context; Line and Text handle them.
		if Safe(h) && !strings.Contains(h, "\n") && len(h) <= MaxLine {
			t.Errorf("hostile string %q called safe", h[:min(len(h), 40)])
		}
	}
}

func TestExactRendering(t *testing.T) {
	for in, want := range map[string]string{
		"feature/login":                 "feature/login",
		"tab\there":                     "tab\there",
		"\x1b[31mred":                   `\x1b[31mred`,
		"a\nb":                          `a\nb`,
		"main\u202egnp":                 "main<U+202E>gnp",
		"\xc2\x9b":                      `\u009b`,
		"\xff":                          "\ufffd",
		"caf\u00e9 \u2713 \u65e5\u672c": "caf\u00e9 \u2713 \u65e5\u672c",
		"":                              "",
	} {
		if got := Line(in, 0); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Text("one\ntwo\r", 0, "> "); got != "one\n> two\\x0d" {
		t.Errorf("Text = %q", got)
	}
	if got := Line("abcdef", 3); got != "abc\u2026(3 more bytes)" {
		t.Errorf("cap = %q", got)
	}
	if !Safe("plain text\n\twith tab") || Safe("\x1b") {
		t.Error("Safe")
	}
}

func FuzzLine(f *testing.F) {
	for _, h := range Hostile[:len(Hostile)-1] {
		f.Add(h)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l := Line(s, 64)
		if hasControl(l, false) || !utf8.ValidString(l) || !Safe(l) {
			t.Fatalf("Line(%q) = %q", s, l)
		}
		x := Text(s, 64, "  ")
		if hasControl(x, true) || !utf8.ValidString(x) {
			t.Fatalf("Text(%q) = %q", s, x)
		}
		if Safe(s) && utf8.RuneCountInString(s) <= 64 && !strings.Contains(s, "\n") && Line(s, 64) != s {
			t.Fatalf("safe text changed: %q -> %q", s, Line(s, 64))
		}
	})
}

// ShellQuote: the shell reads back exactly the word that was quoted.
func TestShellQuote(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ShellQuote is for POSIX shells, which Windows does not have")
	}
	for _, s := range []string{"a.go", "dir/new.txt", "it's here.txt", "-dash", "$(touch x)", "`x`", "a b", "''", "*", "~user", "ü.go", "x;y|z&", ""} {
		out, err := exec.Command("sh", "-c", "printf '%s' "+ShellQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q quoted as %s reads back as %q (%v)", s, ShellQuote(s), out, err)
		}
	}
	if ShellQuote("a.go") != "a.go" || ShellQuote("a b") != "'a b'" {
		t.Error("plain words are left plain, others quoted")
	}
}

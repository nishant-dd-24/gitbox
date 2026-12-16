// Package textsafe makes text that came from the sandbox, or from
// anything else Gitbox does not control, safe to show on the user's
// terminal and in logs (D-042). Branch names, file names, commit
// messages, proxy targets and verification details can hold escape
// sequences that move the cursor, rewrite earlier lines, set the window
// title or hide text, and bidirectional controls that make text read
// differently from what it is.
//
// Every control character except newline and tab is shown as a visible
// escape (`\x1b`, `\u009b`), bidirectional and invisible formatting
// characters as `<U+202E>`, invalid UTF-8 as U+FFFD, and the result is
// capped in length. Nothing is silently dropped, so what the user reads
// is what the text was, in a form that cannot act on the terminal.
package textsafe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits used across Gitbox.
const (
	// MaxLine caps a single-line value: a ref, a path, a host name.
	MaxLine = 512
	// MaxText caps a message, a log line or a list of findings.
	MaxText = 16 << 10
)

// marked lists the formatting characters that are shown by code point:
// bidirectional embeddings, overrides, isolates and marks, zero-width
// characters and line or paragraph separators.
func marked(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, // LRE, RLE, PDF, LRO, RLO
		r >= 0x2066 && r <= 0x2069,            // LRI, RLI, FSI, PDI
		r == 0x200E, r == 0x200F, r == 0x061C, // LRM, RLM, ALM
		r >= 0x200B && r <= 0x200D, r == 0x2060, r == 0xFEFF, // zero width, word joiner, BOM
		r == 0x2028, r == 0x2029, // line and paragraph separators
		r == 0x00AD,                // soft hyphen
		r >= 0xFFF9 && r <= 0xFFFB: // interlinear annotation
		return true
	}
	return false
}

// clean writes s to b, keeping newlines when multiline is set (and
// indenting what follows each one by indent) and tabs always.
func clean(s string, max int, multiline bool, indent string) string {
	var b strings.Builder
	b.Grow(min(len(s), max) + 16)
	n := 0
	for i := 0; i < len(s); {
		if n >= max {
			fmt.Fprintf(&b, "\u2026(%d more bytes)", len(s)-i)
			break
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError)
		case r == '\t':
			b.WriteByte('\t')
		case r == '\n' && multiline:
			b.WriteByte('\n')
			b.WriteString(indent)
		case r == '\n':
			b.WriteString(`\n`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, `\u%04x`, r)
		case marked(r):
			fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Line returns s as one line: newlines are shown as `\n`, and at most
// max characters are kept (MaxLine when max is 0).
func Line(s string, max int) string {
	if max <= 0 {
		max = MaxLine
	}
	return clean(s, max, false, "")
}

// Text returns s keeping newlines and tabs, with each line after the
// first starting with indent, so text cannot pose as a line of its own
// (a forged log entry, a fake prompt). At most max characters are kept
// (MaxText when max is 0).
func Text(s string, max int, indent string) string {
	if max <= 0 {
		max = MaxText
	}
	return clean(s, max, true, indent)
}

// Safe reports whether s would be shown unchanged by Text with no
// indent: valid UTF-8 with no controls but newline and tab, and no
// marked characters.
func Safe(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f) || marked(r) {
			return false
		}
	}
	return true
}

// ShellQuote returns s as one word that a POSIX shell reads back as s,
// for a command shown to copy into a terminal: as it is when it holds
// only characters no shell treats specially, else in single quotes.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./_-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

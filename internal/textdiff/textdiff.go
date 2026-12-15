// Package textdiff writes a unified line diff of two small texts, for
// showing what changed between a recovery snapshot and a workspace. It
// is deliberately simple: a longest-common-subsequence table, refused
// past a size where that would be slow.
package textdiff

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxCells bounds the table: the product of the two texts' line counts.
const MaxCells = 4 << 20

// IsText reports whether b looks like text: valid UTF-8 with no NUL.
func IsText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

func split(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.SplitAfter(string(b), "\n")
	if s[len(s)-1] == "" {
		s = s[:len(s)-1]
	}
	return s
}

type op struct {
	kind byte // ' ', '-', '+'
	line string
}

// Unified returns the diff of a and b in unified format with context
// lines around each change, without the file header. ok is false when
// either side is not text or the texts are too large to compare.
// The lines keep their own newline; a last line without one is followed
// by "\ No newline at end of file".
func Unified(a, b []byte, context int) (lines []string, ok bool) {
	if !IsText(a) || !IsText(b) {
		return nil, false
	}
	x, y := split(a), split(b)
	if len(x) > 0 && len(y) > 0 && len(x)*len(y) > MaxCells {
		return nil, false
	}
	// lcs[i][j]: length of the LCS of x[i:] and y[j:].
	lcs := make([][]int32, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			switch {
			case x[i] == y[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var ops []op
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			ops = append(ops, op{' ', x[i]})
			i++
			j++
		case j < len(y) && (i == len(x) || lcs[i][j+1] > lcs[i+1][j]):
			ops = append(ops, op{'+', y[j]})
			j++
		default:
			ops = append(ops, op{'-', x[i]})
			i++
		}
	}
	return hunks(ops, context), true
}

func hunks(ops []op, context int) []string {
	var out []string
	n := len(ops)
	for start := 0; start < n; {
		// Find the next change.
		c := start
		for c < n && ops[c].kind == ' ' {
			c++
		}
		if c == n {
			break
		}
		lo := c - context
		if lo < start {
			lo = start
		}
		// Extend while changes are within 2*context of each other.
		hi := c
		for {
			for hi < n && ops[hi].kind != ' ' {
				hi++
			}
			next := hi
			for next < n && ops[next].kind == ' ' {
				next++
			}
			if next < n && next-hi <= 2*context {
				hi = next
				continue
			}
			break
		}
		end := hi + context
		if end > n {
			end = n
		}
		// Line numbers at lo.
		a1, b1 := 1, 1
		for _, o := range ops[:lo] {
			if o.kind != '+' {
				a1++
			}
			if o.kind != '-' {
				b1++
			}
		}
		na, nb := 0, 0
		for _, o := range ops[lo:end] {
			if o.kind != '+' {
				na++
			}
			if o.kind != '-' {
				nb++
			}
		}
		out = append(out, fmt.Sprintf("@@ -%s +%s @@\n", rng(a1, na), rng(b1, nb)))
		for _, o := range ops[lo:end] {
			out = append(out, string(o.kind)+o.line)
			if !strings.HasSuffix(o.line, "\n") {
				out[len(out)-1] += "\n"
				out = append(out, "\\ No newline at end of file\n")
			}
		}
		start = end
	}
	return out
}

func rng(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start-1)
	}
	if n == 1 {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, n)
}

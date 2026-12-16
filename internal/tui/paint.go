package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/tui/theme"
)

// seg is a run of text in one style. Its text is made safe for the
// terminal when it is drawn, whoever wrote it.
type seg struct {
	st   theme.Style
	text string
}

func s(st theme.Style, text string) seg { return seg{st, text} }

// painter draws whole lines, each exactly width cells wide, so every cell
// of the screen is painted with the spec's surfaces (D-066).
type painter struct {
	p theme.Profile
	w int
}

// safe makes text one terminal line: controls and marked characters are
// shown escaped (textsafe), and tabs become spaces so widths are known.
func safe(text string) string {
	return strings.ReplaceAll(textsafe.Line(text, 0), "\t", "    ")
}

// inherit gives a segment the line's colours where it has none of its
// own, so no text is left in the terminal's own colour on the spec's
// paper, and the line's reverse video, which stands for the background
// where the terminal is not painted.
func inherit(base, st theme.Style) theme.Style {
	if st.Bg == nil {
		st.Bg = base.Bg
	}
	if st.Fg == nil {
		st.Fg = base.Fg
	}
	st.Rev = st.Rev || base.Rev
	return st
}

// render draws segs into at most width cells, cutting the last one that
// does not fit with an ellipsis, and returns the cells used.
func (pt painter) render(base theme.Style, width int, segs []seg) (string, int) {
	var b strings.Builder
	used := 0
	for _, sg := range segs {
		t := safe(sg.text)
		cut := used+ansi.StringWidth(t) > width
		if cut {
			t = ansi.Truncate(t, width-used, "…")
		}
		b.WriteString(inherit(base, sg.st).Render(pt.p, t))
		used += ansi.StringWidth(t)
		if cut {
			break
		}
	}
	return b.String(), used
}

// line draws one screen line: segs from the left, filled to the width
// with the base style.
func (pt painter) line(base theme.Style, segs ...seg) string {
	return pt.split(base, segs, nil)
}

// split draws left from the left edge and right against the right edge;
// right keeps its place and left is cut first.
func (pt painter) split(base theme.Style, left, right []seg) string {
	r, rw := pt.render(base, pt.w, right)
	gap := 0
	if rw > 0 {
		gap = 1
	}
	l, lw := pt.render(base, max(pt.w-rw-gap, 0), left)
	fill := pt.w - lw - rw
	return l + base.Render(pt.p, strings.Repeat(" ", fill)) + r
}

// wrap breaks prose into lines of at most width cells, never wider than
// the 72-column measure (D-028).
func wrap(text string, width int) []string {
	width = min(width, theme.Prose)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		w := ansi.Wordwrap(safe(para), width, "")
		for _, l := range strings.Split(w, "\n") {
			out = append(out, ansi.Truncate(l, width, "…"))
		}
	}
	return out
}

// elide fits a name into w cells by cutting its middle, so both its start
// and its end (a file's name, a branch's number) stay readable.
func elide(name string, w int) string {
	sw := ansi.StringWidth(name)
	if sw <= w {
		return name
	}
	if w < 2 {
		return ansi.Truncate(name, w, "")
	}
	head := (w - 1) / 3
	tail := w - 1 - head
	return ansi.Truncate(name, head, "") + "…" + ansi.TruncateLeft(name, sw-tail, "")
}

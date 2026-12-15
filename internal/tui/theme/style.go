package theme

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/colorprofile"
)

// Basic is one of the terminal's own sixteen colours, used when it takes
// no more (D-066); Default keeps the terminal's own colour.
type Basic int

// The basic colours a token falls back to.
const (
	Default Basic = -1
	Red     Basic = 1
	Green   Basic = 2
	Yellow  Basic = 3
	Blue    Basic = 4
)

// Token is one of the spec's colours: its CSS name, its value and the
// terminal colour it falls back to in sixteen colours.
type Token struct {
	Name  string
	Value color.RGBA
	Basic Basic
}

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 0xFF} }

// Profile is what the terminal can show.
type Profile int

// Profiles, from least to most.
const (
	NoColor   Profile = iota // attributes only (NO_COLOR, TERM=dumb, not a terminal)
	Colors16                 // the terminal's own background and foreground
	Colors256                // the spec's surfaces, nearest of 256
	TrueColor                // the spec's surfaces exactly
)

func (p Profile) String() string {
	return [...]string{"no colour", "16 colours", "256 colours", "24-bit colour"}[p]
}

// Detect reads what the terminal takes from the environment alone
// (TERM, COLORTERM, NO_COLOR, CLICOLOR, CLICOLOR_FORCE): it runs no
// program and reads no terminfo file (D-065). tty says whether the
// output is a terminal.
func Detect(env []string, tty bool) Profile {
	if !tty {
		return NoColor
	}
	switch colorprofile.Env(env) {
	case colorprofile.TrueColor:
		return TrueColor
	case colorprofile.ANSI256:
		return Colors256
	case colorprofile.ANSI:
		return Colors16
	}
	return NoColor
}

// Paints says whether the profile paints the spec's surfaces.
func (p Profile) Paints() bool { return p >= Colors256 }

// Style is how a piece of text looks: colours by token and attributes.
// A nil Fg or Bg leaves the terminal's own.
type Style struct {
	Fg, Bg                    *Token
	Bold, Dim, Underline, Rev bool
}

// Fg starts a style with a foreground.
func Fg(t Token) Style { return Style{Fg: &t} }

// On sets the background.
func (s Style) On(t Token) Style { s.Bg = &t; return s }

// Strong is the style in bold.
func (s Style) Strong() Style { s.Bold = true; return s }

// Faint is the style dimmed.
func (s Style) Faint() Style { s.Dim = true; return s }

// Under is the style underlined.
func (s Style) Under() Style { s.Underline = true; return s }

// Reverse swaps foreground and background.
func (s Style) Reverse() Style { s.Rev = true; return s }

// SGR is the escape sequence that turns the style on for profile p, or ""
// when it changes nothing. Reset is the one that turns it off.
func (s Style) SGR(p Profile) string {
	var parts []string
	if s.Bold {
		parts = append(parts, "1")
	}
	if s.Dim {
		parts = append(parts, "2")
	}
	if s.Underline {
		parts = append(parts, "4")
	}
	if s.Rev {
		parts = append(parts, "7")
	}
	if s.Fg != nil {
		parts = append(parts, colour(*s.Fg, p, false)...)
	}
	if s.Bg != nil {
		parts = append(parts, colour(*s.Bg, p, true)...)
	}
	if len(parts) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// Reset turns every attribute and colour off.
const Reset = "\x1b[m"

// Render wraps text in the style, for profile p. Text must already be
// safe for the terminal: Render adds codes, it does not remove any.
func (s Style) Render(p Profile, text string) string {
	on := s.SGR(p)
	if on == "" || text == "" {
		return text
	}
	return on + text + Reset
}

func colour(t Token, p Profile, bg bool) []string {
	base := 38
	if bg {
		base = 48
	}
	switch p {
	case TrueColor:
		c := t.Value
		return []string{strconv.Itoa(base), "2", strconv.Itoa(int(c.R)), strconv.Itoa(int(c.G)), strconv.Itoa(int(c.B))}
	case Colors256:
		return []string{strconv.Itoa(base), "5", strconv.Itoa(Index256(t.Value))}
	case Colors16:
		if t.Basic == Default || bg {
			return nil // the terminal keeps its own surfaces
		}
		return []string{strconv.Itoa(base - 8 + int(t.Basic))}
	}
	return nil
}

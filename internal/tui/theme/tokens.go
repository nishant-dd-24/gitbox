// Package theme is the TUI's one source of colour, spacing and text
// attributes (D-028, D-066). Its colour values are Nishant's tokens from
// docs/ui/DESIGN.md §2, unchanged: the light value of each, as the
// terminal has one theme. A test compares them with the spec.
// Widgets take a Style built from these tokens and never write escape
// codes themselves.
package theme

// Surfaces: paper; no pure black or white.
var (
	BgBase         = Token{"--bg-base", rgb(0xFA, 0xF9, 0xF7), Default}
	BgRecessed     = Token{"--bg-recessed", rgb(0xF2, 0xF1, 0xEE), Default}
	BgElevated     = Token{"--bg-elevated", rgb(0xFE, 0xFE, 0xFD), Default}
	BgHover        = Token{"--bg-hover", rgb(0xEB, 0xEA, 0xE7), Default}
	BgWarnSubtle   = Token{"--bg-warn-subtle", rgb(0xFA, 0xF2, 0xE6), Default}
	BgDangerSubtle = Token{"--bg-danger-subtle", rgb(0xFB, 0xEE, 0xEC), Default}
	BgOkSubtle     = Token{"--bg-ok-subtle", rgb(0xEC, 0xF6, 0xEF), Default}
)

// Borders.
var (
	BorderHairline = Token{"--border-hairline", rgb(0xE4, 0xE3, 0xE0), Default}
	BorderSoft     = Token{"--border-soft", rgb(0xCA, 0xC9, 0xC5), Default}
	BorderStrong   = Token{"--border-strong", rgb(0x8C, 0x8B, 0x84), Default}
)

// Ink.
var (
	InkPrimary   = Token{"--ink-primary", rgb(0x18, 0x19, 0x1B), Default}
	InkSecondary = Token{"--ink-secondary", rgb(0x54, 0x57, 0x5B), Default}
	InkInverse   = Token{"--ink-inverse", rgb(0xFA, 0xFA, 0xF9), Default}
)

// The accent: the one interactive hue.
var (
	AccentPrimary = Token{"--accent-primary", rgb(0x1B, 0x4D, 0x7E), Blue}
	AccentHover   = Token{"--accent-hover", rgb(0x14, 0x3B, 0x61), Blue}
	ButtonBg      = Token{"--button-bg", rgb(0x1B, 0x4D, 0x7E), Blue}
	ButtonHover   = Token{"--button-hover", rgb(0x14, 0x3B, 0x61), Blue}
	AccentSubtle  = Token{"--accent-subtle", rgb(0xE9, 0xF1, 0xF9), Default}
)

// Semantic colours, for state only.
var (
	StateOk      = Token{"--state-ok", rgb(0x1F, 0x6E, 0x43), Green}
	StateWarn    = Token{"--state-warn", rgb(0x8C, 0x52, 0x10), Yellow}
	StateDanger  = Token{"--state-danger", rgb(0xB4, 0x23, 0x18), Red}
	ButtonDanger = Token{"--button-danger", rgb(0xB4, 0x23, 0x18), Red}
)

// Diff.
var (
	DiffAddBg  = Token{"--diff-add-bg", rgb(0xE9, 0xF5, 0xEE), Default}
	DiffAddInk = Token{"--diff-add-ink", rgb(0x16, 0x52, 0x32), Green}
	DiffDelBg  = Token{"--diff-del-bg", rgb(0xFC, 0xEC, 0xEB), Default}
	DiffDelInk = Token{"--diff-del-ink", rgb(0x8E, 0x1B, 0x13), Red}
)

// Tokens lists every colour token, for the test against the spec.
var Tokens = []Token{
	BgBase, BgRecessed, BgElevated, BgHover, BgWarnSubtle, BgDangerSubtle, BgOkSubtle,
	BorderHairline, BorderSoft, BorderStrong,
	InkPrimary, InkSecondary, InkInverse,
	AccentPrimary, AccentHover, ButtonBg, ButtonHover, AccentSubtle,
	StateOk, StateWarn, StateDanger, ButtonDanger,
	DiffAddBg, DiffAddInk, DiffDelBg, DiffDelInk,
}

// Layout in character cells: the terminal adaptations of the spec's
// spacing, measure and layout tokens (D-028).
const (
	MinWidth  = 80 // smallest usable terminal (D-066)
	MinHeight = 24
	Prose     = 72 // prose wraps here (the spec's 65ch measure, D-028)
	Rail      = 30 // the left rail at 80 to 119 columns
	RailWide  = 38 // the left rail from 120 columns
	WideFrom  = 120
	Pad       = 1 // space inside a panel, left and right
	Gap       = 2 // between columns of a table or list
)

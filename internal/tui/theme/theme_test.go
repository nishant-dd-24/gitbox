package theme

import (
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// specColours reads every colour of the spec's token block: its light
// value and its dark one, which are the same where only one is given.
func specColours(t *testing.T) (light, dark map[string]string) {
	t.Helper()
	b, err := os.ReadFile("../../../docs/ui/DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	light, dark = map[string]string{}, map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):\s*(?:#([0-9A-Fa-f]{6})|light-dark\(#([0-9A-Fa-f]{6}), #([0-9A-Fa-f]{6})\));`).FindAllStringSubmatch(string(b), -1) {
		light[m[1]], dark[m[1]] = strings.ToUpper(m[2]+m[3]), strings.ToUpper(m[2]+m[4])
	}
	if len(light) < 20 {
		t.Fatalf("read only %d colours from the spec", len(light))
	}
	return light, dark
}

// The tokens are the spec's §2 exactly: every colour there is here under
// its name with its light value, and nothing else is (D-031, D-066, D-087).
func TestTokensMatchSpec(t *testing.T) {
	spec, _ := specColours(t)
	seen := map[string]bool{}
	for _, tok := range Tokens {
		c := tok.Value
		got := strings.ToUpper(hex2(c.R) + hex2(c.G) + hex2(c.B))
		if want, ok := spec[tok.Name]; !ok || got != want || seen[tok.Name] {
			t.Errorf("%s = #%s, spec has #%s", tok.Name, got, want)
		}
		seen[tok.Name] = true
	}
	for name := range spec {
		if !seen[name] {
			t.Errorf("spec colour %s has no token", name)
		}
	}
}

func hex2(v uint8) string { return string("0123456789ABCDEF"[v>>4]) + string("0123456789ABCDEF"[v&15]) }

// Every ink reads on every surface at WCAG AA (4.5:1): in the light
// theme exactly and as the terminal's nearest 256 colours, in the dark
// theme, which only the page has, exactly. The words on a filled button
// do too, and the edge of a text box has 3:1 where one can stand (D-087).
func TestContrast(t *testing.T) {
	inks := []Token{InkPrimary, InkSecondary, AccentPrimary, AccentHover, StateOk, StateWarn, StateDanger, DiffAddInk, DiffDelInk}
	surfaces := []Token{BgBase, BgRecessed, BgElevated, BgHover, BgWarnSubtle, BgDangerSubtle, BgOkSubtle, DiffAddBg, DiffDelBg, AccentSubtle}
	light, dark := specColours(t)
	for theme, spec := range map[string]map[string]string{"light": light, "dark": dark} {
		check := func(ink, on Token, least float64) {
			a, b := parse(t, spec[ink.Name]), parse(t, spec[on.Name])
			if c := Contrast(a, b); c < least {
				t.Errorf("%s: %s on %s: %.2f", theme, ink.Name, on.Name, c)
			}
			if c := Contrast(Color256(Index256(a)), Color256(Index256(b))); theme == "light" && least >= 4.5 && c < least {
				t.Errorf("256 colours: %s on %s: %.2f", ink.Name, on.Name, c)
			}
		}
		for _, on := range surfaces {
			for _, ink := range inks {
				check(ink, on, 4.5)
			}
		}
		for _, on := range []Token{ButtonBg, ButtonHover, ButtonDanger} {
			check(InkInverse, on, 4.5)
		}
		for _, on := range []Token{BgBase, BgElevated, BgRecessed} {
			check(BorderStrong, on, 3)
			check(AccentPrimary, on, 3) // the focus line
		}
	}
}

func parse(t *testing.T, hex string) color.RGBA {
	t.Helper()
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil || len(hex) != 6 {
		t.Fatalf("not a colour: %q", hex)
	}
	return rgb(uint8(n>>16), uint8(n>>8), uint8(n))
}

func TestIndex256(t *testing.T) {
	for i := 16; i < 256; i++ {
		if got := Index256(Color256(i)); got != i {
			t.Errorf("Index256(Color256(%d)) = %d", i, got)
		}
	}
	if Color256(16) != rgb(0, 0, 0) || Color256(231) != rgb(255, 255, 255) || Color256(232) != rgb(8, 8, 8) || Color256(255) != rgb(238, 238, 238) {
		t.Error("palette ends")
	}
}

func TestDetect(t *testing.T) {
	// Windows sets no TERM. Its own console has had 24-bit colour since
	// Windows 10, so there an empty environment is not a poor terminal.
	unnamed := NoColor
	if runtime.GOOS == "windows" {
		unnamed = TrueColor
	}
	for _, c := range []struct {
		env  string
		tty  bool
		want Profile
	}{
		{"TERM=xterm-256color COLORTERM=truecolor", true, TrueColor},
		{"TERM=xterm-256color", true, Colors256},
		{"TERM=xterm", true, Colors16},
		{"TERM=linux", true, Colors16},
		{"TERM=dumb COLORTERM=truecolor", true, NoColor},
		{"", true, unnamed},
		{"NO_COLOR=1", true, NoColor},
		{"", false, NoColor},
		{"TERM=xterm-256color COLORTERM=truecolor NO_COLOR=1", true, NoColor},
		{"TERM=xterm-256color", false, NoColor},
	} {
		if got := Detect(strings.Fields(c.env), c.tty); got != c.want {
			t.Errorf("%q tty=%v: %v, want %v", c.env, c.tty, got, c.want)
		}
	}
}

func TestStyle(t *testing.T) {
	s := Fg(StateDanger).On(BgBase).Strong()
	for p, want := range map[Profile]string{
		TrueColor: "\x1b[1;38;2;180;35;24;48;2;250;249;247mx\x1b[m",
		Colors256: "\x1b[1;38;5;" + itoa(Index256(StateDanger.Value)) + ";48;5;" + itoa(Index256(BgBase.Value)) + "mx\x1b[m",
		Colors16:  "\x1b[1;31mx\x1b[m",
		NoColor:   "\x1b[1mx\x1b[m",
	} {
		if got := s.Render(p, "x"); got != want {
			t.Errorf("%v: %q, want %q", p, got, want)
		}
	}
	// Sixteen colours keep the terminal's own ink and surfaces.
	if got := Fg(InkSecondary).On(BgRecessed).Render(Colors16, "x"); got != "x" {
		t.Errorf("16 colours: %q", got)
	}
	if got := (Style{}).Render(TrueColor, "x"); got != "x" {
		t.Errorf("empty style: %q", got)
	}
	if got := Fg(AccentPrimary).Reverse().Under().Faint().Render(NoColor, "x"); got != "\x1b[2;4;7mx\x1b[m" {
		t.Errorf("attributes: %q", got)
	}
	if TrueColor.String() != "24-bit colour" || !Colors256.Paints() || Colors16.Paints() {
		t.Error("profile names")
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// Outside this package the TUI writes no escape code, colour value or
// colour number of its own (D-028; spec §6.3).
func TestNoRawStyleOutsideTheme(t *testing.T) {
	bad := regexp.MustCompile(`\\x1b|\\033|\\u001b|#[0-9A-Fa-f]{6}\b|color\.RGBA|\b38;[25];|\b48;[25];`)
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "theme" {
			return filepath.SkipDir
		}
		// Tests feed hostile escape codes on purpose.
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if bad.MatchString(line) {
				t.Errorf("%s:%d: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bad.MatchString(`"\x1b[1m"`) || !bad.MatchString("#1B4D7E") {
		t.Fatal("the check catches nothing")
	}
}

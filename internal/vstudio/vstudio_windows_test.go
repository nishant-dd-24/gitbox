package vstudio

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

func TestEncode(t *testing.T) {
	for _, c := range []struct{ name, text, disk, want, version string }{
		{"plain", "int a;\r\n", "int b;\r\n", "int a;\r\n", "17.0"},
		{"plain, for an old code page", "// preço", "// x", "// pre\xe7o", "17.0"},
		{"plain, with more than that page has", "// कीमत", "// x", "\xEF\xBB\xBF// कीमत", "17.0"},
		{"with a mark", "a", "\xEF\xBB\xBFb", "\xEF\xBB\xBFa", "17.0"},
		{"UTF-8 without a mark", "é", "ü", "é", "17.0"},
		{"UTF-16", "a", "\xFF\xFEb\x00", "\xFF\xFEa\x00", "17.0"},
		{"UTF-16, high byte first", "a😀", "\xFE\xFF\x00b", "\xFE\xFF\x00a\xD8\x3D\xDE\x00", "17.0"},
		{"an old code page", "caf\u00e9", "th\xe9", "caf\xe9", "17.0"},
		{"more than that page has", "नमस्ते", "th\xe9", "\xEF\xBB\xBFनमस्ते", "17.0"},
		{"plain, with more, in 2026", "// preço कीमत", "// x", "// preço कीमत", "18.0"},
		{"an old code page, in 2026", "caf\u00e9", "th\xe9", "caf\xe9", "18.0"},
		{"more than that page has, in 2026", "नमस्ते", "th\xe9", "\xEF\xBB\xBFनमस्ते", "18.0"},
	} {
		if strings.Contains(c.name, "old code page") {
			if _, ok := winsys.ToANSI("é"); !ok {
				continue // this PC uses UTF-8 or a page without the letter
			}
		}
		got, fits := Encode(c.text, []byte(c.disk), c.version)
		if string(got) != c.want || fits == strings.Contains(c.name, "that page has") {
			t.Errorf("%s: %q %v, want %q", c.name, got, fits, c.want)
		}
	}
	if got, fits := Encode("a", nil, "17.0"); string(got) != "\xEF\xBB\xBFa" || !fits {
		t.Errorf("without a file: %q %v", got, fits)
	}
}

func TestWithin(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Student Web")
	os.MkdirAll(filepath.Join(folder, "Pages"), 0o755)
	os.WriteFile(filepath.Join(folder, "Pages", "Default.aspx"), nil, 0o644)
	other := filepath.Join(t.TempDir(), "way")
	if out, err := exec.Command(filepath.Join(winsys.SystemDirectory(), "cmd.exe"), "/c", "mklink", "/J", other, folder).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for path, want := range map[string]string{
		filepath.Join(folder, "Pages", "Default.aspx"):                  "Pages/Default.aspx",
		strings.ToUpper(filepath.Join(folder, "Pages", "Default.aspx")): "PAGES/DEFAULT.ASPX",
		filepath.Join(other, "Pages", "Default.aspx"):                   "Pages/Default.aspx",
		folder + `\Pages\..\..\x`:                                       "",
		folder + " 2\\x":                                                "",
		folder:                                                          "",
		"TextFile1.txt":                                                 "",
		`C:\Windows\win.ini`:                                            "",
	} {
		if got, ok := Within(folder, path); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", path, got, ok, want)
		}
	}
}

// The answers that came before a helper was ended count.
func TestParse(t *testing.T) {
	got := Parse(strings.NewReader(`{"pid":1,"unsaved":[{"path":"C:\\a","kind":"document","text":""}]}` + "\nnonsense\n" + `{"pid":2,"trouble":"busy"}` + "\n" + `{"pid":3,"uns`))
	if len(got) != 2 || got[0].Unsaved[0].Text == nil || got[1].Trouble != "busy" {
		t.Errorf("%+v", got)
	}
}

func TestClean(t *testing.T) {
	if got := clean(" a\r\nb\x00\xff ", 100); got != "a  b ?" {
		t.Errorf("%q", got)
	}
	if got := clean("aé", 2); got != "a" {
		t.Errorf("%q", got)
	}
}

// A process that is no Visual Studio, and one that is not there, give no
// usable answer, and the table of running objects can be read.
func TestAskNobody(t *testing.T) {
	var got []Window
	Ask(DoRead, Inside(`C:\x`), []uint32{uint32(os.Getpid()), 0xFFFFFFF0}, func(w Window) { got = append(got, w) })
	if len(got) != 2 || got[0].Trouble == "" || got[1].Trouble == "" {
		t.Errorf("%+v", got)
	}
}

func TestMainRefuses(t *testing.T) {
	for _, args := range [][]string{nil, {"list", `C:\x`}, {"other", `C:\x`, "1"}, {"list", "x", "1"}, {"list", `C:\x\..`, "1"}, {"list", `C:\x`, "a"}} {
		if Main(args) == 0 {
			t.Errorf("%q was accepted", args)
		}
	}
}

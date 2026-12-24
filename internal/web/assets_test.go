package web

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// tokens.css is the spec's section 2 block, byte for byte (D-031, D-067).
func TestTokensAreTheSpecs(t *testing.T) {
	spec, err := os.ReadFile("../../docs/ui/DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(spec)
	i := strings.Index(s, "```css\n")
	if i < 0 {
		t.Fatal("the spec has no css block")
	}
	s = s[i+len("```css\n"):]
	block := s[:strings.Index(s, "```")]
	got, err := fs.ReadFile(Assets(), "tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != block {
		t.Error("tokens.css differs from docs/ui/DESIGN.md section 2; change the spec first")
	}
}

// The fonts are the files reviewed in D-067; a changed font is a change
// to review, so its hash is pinned here.
func TestFontsArePinned(t *testing.T) {
	want := map[string]string{
		"fonts/IBMPlexSans-Regular.woff2":  "78efbe80177406a1b80d5925e706e3366290bf0d5309d7b0bd2d7f0d607f3c4c",
		"fonts/IBMPlexSans-Medium.woff2":   "0497fab52b9c10f9efbec00be509b16d449a1e277098f03af929ef1e7cbddb54",
		"fonts/IBMPlexSans-SemiBold.woff2": "0fe2655c3c88b0b4c578b0046333fde7fb60d18419b9d07b4a1e115ac893e7f6",
		"fonts/IBMPlexMono-Regular.woff2":  "ba204497f16b6d334cee9d1e963a831b73e3a56e1d6300a8489d18df7214b350",
		"fonts/IBMPlexMono-SemiBold.woff2": "6a825b4824c01cbb401e829e5a066a1818411bcb3538b5a5792c5ca9b82343c3",
	}
	a := Assets()
	ents, _ := fs.ReadDir(a, "fonts")
	for _, e := range ents {
		n := "fonts/" + e.Name()
		if strings.HasSuffix(n, ".woff2") {
			if _, ok := want[n]; !ok {
				t.Errorf("%s is not a reviewed font", n)
			}
		}
	}
	for n, h := range want {
		b, err := fs.ReadFile(a, n)
		if err != nil {
			t.Errorf("%s: %v", n, err)
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != h {
			t.Errorf("%s changed", n)
		}
		if !strings.HasPrefix(string(b), "wOF2") {
			t.Errorf("%s is not WOFF2", n)
		}
	}
	lic, err := fs.ReadFile(a, "fonts/LICENSE.txt")
	if err != nil || !strings.Contains(string(lic), "SIL OPEN FONT LICENSE Version 1.1") {
		t.Errorf("the fonts' licence is missing: %v", err)
	}
	css, _ := fs.ReadFile(a, "fonts.css")
	for n := range want {
		if !strings.Contains(string(css), `url("`+n+`")`) {
			t.Errorf("fonts.css does not load %s", n)
		}
	}
}

var (
	rawColour = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(`)
	rawPixels = regexp.MustCompile(`\b\d+(\.\d+)?px\b`)
	fontName  = regexp.MustCompile(`(?i)font-family\s*:\s*[^v\s]|IBM Plex|\bsans-serif\b|\bmonospace\b|\bserif\b`)
	noOutline = regexp.MustCompile(`outline(-style|-width)?\s*:\s*(none|0)\b`)
	external  = regexp.MustCompile(`(?i)\bhttps?://|//[a-z0-9.-]+\.[a-z]{2,}/|@import`)
)

// Only tokens.css and fonts.css name colours, sizes and fonts; nothing
// reaches another origin (spec §6.3, D-067).
func TestNoRawStyleOutsideTokens(t *testing.T) {
	err := fs.WalkDir(Assets(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, "fonts/") || p == "icon.svg" { // which scripts/icon draws and tests
			return err
		}
		b, err := fs.ReadFile(Assets(), p)
		if err != nil {
			return err
		}
		s := string(b)
		if m := external.FindString(s); m != "" {
			t.Errorf("%s reaches another origin: %q", p, m)
		}
		if p == "tokens.css" || p == "fonts.css" {
			return nil
		}
		if m := noOutline.FindString(s); m != "" {
			t.Errorf("%s has %q: without a line nobody sees where the keyboard is (F-06)", p, m)
		}
		for _, re := range []*regexp.Regexp{rawColour, rawPixels, fontName} {
			if m := re.FindString(s); m != "" {
				t.Errorf("%s has %q; use a token from tokens.css", p, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The page sets text, never markup, and runs no code it builds (D-069);
// styles come from app.css, since the CSP allows no inline style.
func TestPageSetsTextNotMarkup(t *testing.T) {
	scripts, err := fs.Glob(Assets(), "*.js")
	if err != nil || len(scripts) < 10 {
		t.Fatalf("the page's scripts: %q %v", scripts, err)
	}
	for _, name := range scripts {
		b, err := fs.ReadFile(Assets(), name)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", ".style", "setAttribute(\"style\"", "javascript:"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s uses %s", name, bad)
			}
		}
		// A part that cannot be read in one go is two parts (W-01).
		if n := strings.Count(s, "\n"); n > 400 {
			t.Errorf("%s has %d lines, more than 400", name, n)
		}
	}
	html, _ := fs.ReadFile(Assets(), "index.html")
	if regexp.MustCompile(`<script>|<style|\sstyle=|\son[a-z]+=`).Match(html) {
		t.Error("index.html has inline script, style or a handler; the CSP refuses them")
	}
}

// The picture that a phone scans to sign in leads to GitHub's own page and
// nowhere else. It was read by a program when it was made; a changed one is
// a change to review, so it is pinned like the fonts.
func TestPictureToScanIsPinned(t *testing.T) {
	html, err := fs.ReadFile(Assets(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<template id="qr"><svg viewBox="0 0 37 37" role="img" aria-label="QR picture of github.com/login/device" [^>]*><path d="([^"]*)"`).FindSubmatch(html)
	if m == nil {
		t.Fatal("no picture to scan")
	}
	sum := sha256.Sum256(m[1])
	if got := hex.EncodeToString(sum[:]); got != "4a82ecb4234bec11029165a6a2afb998a1d89230764e66861f1399f1fdf6c5b7" {
		t.Errorf("the picture changed: %s", got)
	}
}

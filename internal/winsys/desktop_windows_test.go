package winsys

import (
	"path/filepath"
	"strings"
	"testing"
)

// The browser is a program, whatever .html files open in.
func TestDefaultBrowser(t *testing.T) {
	exe, err := DefaultBrowser()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Ext(exe), ".exe") {
		t.Errorf("%q is no program", exe)
	}
	t.Log(exe)
}

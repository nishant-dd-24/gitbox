//go:build !windows

package session

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// The session manager drives backends only through the lifecycle
// interface (D-037): no file here imports a particular backend.
func TestNoBackendSpecificImports(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			if p := strings.Trim(im.Path.Value, `"`); strings.Contains(p, "/internal/backend/") {
				t.Errorf("%s imports %s", name, p)
			}
		}
	}
}

// Package web is Gitbox's local web UI (PLAN 16; D-031, D-032, D-049,
// D-067): a page embedded in the binary and served on 127.0.0.1 to the
// session's owner. It shows and asks; every Git operation is an
// internal/app call, as for the TUI.
package web

import (
	"embed"
	"io/fs"
)

//go:embed assets
var embedded embed.FS

// Assets is the page: HTML, styles, scripts and fonts, nothing fetched
// from anywhere else.
func Assets() fs.FS {
	sub, err := fs.Sub(embedded, "assets")
	if err != nil {
		panic(err) // the directory is embedded above
	}
	return sub
}

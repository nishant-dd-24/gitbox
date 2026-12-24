package gitop

import "github.com/nishant-dd-24/gitbox/internal/winsys"

// foldName is a path as the file system compares it.
func foldName(p string) string { return winsys.UpperName(p) }

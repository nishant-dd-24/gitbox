//go:build !windows

package gitop

// foldName is a path as the file system compares it.
func foldName(p string) string { return p }

//go:build !windows

package config

// machineFile: on Linux every user has their own Gitbox.
func machineFile() string { return "" }

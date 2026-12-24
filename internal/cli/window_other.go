//go:build !windows

package cli

func keepWindow(Env) func() { return func() {} }

func showWindow() {}

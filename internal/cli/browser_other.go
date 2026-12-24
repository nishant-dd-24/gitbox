//go:build !windows

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// browserNote is what to know when the browser cannot open the file.
const browserNote = "A browser installed as a snap or Flatpak (Ubuntu's Firefox is one) may not be allowed to open the file; use the address and the code then."

// browserLimit is how long xdg-open has to say that it could not open a
// browser. One still running after it is running the browser itself.
const browserLimit = 15 * time.Second

// openWindow would open a window of its own; here nothing does.
var openWindow func(ctx context.Context, path string) error

// openBrowser opens path in the desktop's browser, and returns when
// xdg-open has ended, at browserLimit, or when ctx ends. The browser is
// the user's: it gets a session of its own, so Ctrl-C here does not
// reach it, and it is never stopped. Tests replace openBrowser.
var openBrowser = func(ctx context.Context, path string) error {
	xdg, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open is not installed")
	}
	// Only the launch file's path is on the command line, never the
	// token (D-068).
	c := exec.Command(xdg, path)
	// Stdin, Stdout and Stderr stay nil, which is /dev/null: any writer
	// here would be a pipe that the browser inherits and Wait waits on.
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	limit := time.NewTimer(browserLimit)
	defer limit.Stop()
	select {
	case err := <-done:
		return err
	case <-limit.C:
		return nil
	case <-ctx.Done():
		return nil
	}
}

// hasDesktop reports whether a graphical session is there to open a
// browser in.
func hasDesktop() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

package cli

import (
	"bufio"
	"os"
	"os/signal"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// ownWindow is whether the console was opened for Gitbox alone. Tests
// replace it.
var ownWindow = winsys.OwnConsole

// keepWindow keeps the window that the Start menu opened: it closes with
// Gitbox, and the last words with it. The function it returns waits for
// Enter, unless the window or Windows itself is being closed.
func keepWindow(env Env) func() {
	if !ownWindow() {
		return func() {}
	}
	closed := make(chan os.Signal, 1)
	signal.Notify(closed, syscall.SIGTERM)
	return func() {
		sayf(env.Stdout, "\nPress Enter to close this window. ")
		enter := make(chan struct{})
		go func() {
			bufio.NewReader(env.Stdin).ReadString('\n')
			close(enter)
		}()
		select {
		case <-closed:
		case <-enter:
		}
		signal.Stop(closed)
	}
}

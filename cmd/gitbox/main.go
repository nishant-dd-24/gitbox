// Command gitbox runs a disposable, isolated development environment.
package main

import (
	"os"

	"github.com/nishant-dd-24/gitbox/internal/cli"
)

func main() {
	if len(os.Args) > 1 {
		if code, ours := internalCommand(os.Args[1], os.Args[2:]); ours {
			os.Exit(code)
		}
	}
	os.Exit(cli.Main(os.Args[1:], cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
}

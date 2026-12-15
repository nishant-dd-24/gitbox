// Command gitbox runs a disposable, isolated development environment.
package main

import (
	"encoding/json"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/cli"
	"github.com/nishant-dd-24/gitbox/internal/gitprep"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/shim"
	"github.com/nishant-dd-24/gitbox/internal/verify"
)

func main() {
	// Internal subcommands run inside the sandbox. They are not part of the
	// public CLI and take no user input beyond their fixed arguments.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__noop":
			return
		case "__init":
			os.Exit(sandboxinit.Main(os.Args[2:]))
		case "__gitprep":
			os.Exit(gitprep.Main(os.Args[2:]))
		case "__shim":
			os.Exit(shim.Main(os.Args[2:]))
		case "__probe":
			rep := verify.Collect(os.Args[2:], bwrap.InsideBinary)
			if err := json.NewEncoder(os.Stdout).Encode(rep); err != nil {
				os.Exit(1)
			}
			return
		}
	}
	os.Exit(cli.Main(os.Args[1:], cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
}

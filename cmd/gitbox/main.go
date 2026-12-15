// Command gitbox runs a disposable, isolated development environment.
package main

import (
	"encoding/json"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/verify"
	"github.com/nishant-dd-24/gitbox/internal/version"
)

func main() {
	// Internal subcommands run inside the sandbox. They are not part of the
	// public CLI and take no user input beyond their fixed arguments.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "__noop":
			return
		case "__probe":
			rep := verify.Collect(os.Args[2:], bwrap.InsideBinary)
			if err := json.NewEncoder(os.Stdout).Encode(rep); err != nil {
				os.Exit(1)
			}
			return
		case "--version":
			os.Stdout.WriteString(version.String() + "\n")
			return
		}
	}
	os.Stderr.WriteString("gitbox: not implemented yet\n")
	os.Exit(2)
}

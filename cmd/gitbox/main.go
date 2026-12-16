// Command gitbox runs a disposable, isolated development environment.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/backend/bwrap"
	"github.com/nishant-dd-24/gitbox/internal/cli"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/gitprep"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
	"github.com/nishant-dd-24/gitbox/internal/sandboxinit"
	"github.com/nishant-dd-24/gitbox/internal/shim"
	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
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
		case "__snaplist":
			os.Exit(recovery.ListMain(os.Args[2:]))
		case "__recoverpush":
			os.Exit(recovery.PushMain(os.Args[2:]))
		case "__gitop":
			os.Exit(gitop.Main(os.Args[2:]))
		case "__courier":
			os.Exit(gitop.CourierMain(os.Args[2:]))
		case "__probe":
			args := os.Args[2:]
			// Probes take the same system call filter as sessions
			// (D-035), so --check reports what a session gets.
			if len(args) > 0 && args[0] == "--filter" {
				if err := sysfilter.Install(sysfilter.Options{}); err != nil {
					fmt.Fprintln(os.Stderr, "gitbox __probe:", err)
					os.Exit(1)
				}
				args = args[1:]
			}
			rep := verify.Collect(args, bwrap.InsideBinary)
			if err := json.NewEncoder(os.Stdout).Encode(rep); err != nil {
				os.Exit(1)
			}
			return
		}
	}
	os.Exit(cli.Main(os.Args[1:], cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
}

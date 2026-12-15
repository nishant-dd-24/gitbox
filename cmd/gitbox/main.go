// Command gitbox runs a disposable, isolated development environment.
package main

import (
	"fmt"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(version.String())
		return
	}
	fmt.Fprintln(os.Stderr, "gitbox: not implemented yet")
	os.Exit(2)
}

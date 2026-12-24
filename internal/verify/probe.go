//go:build !windows

package verify

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/nishant-dd-24/gitbox/internal/sysfilter"
)

// ProbeMain is `__probe [--filter] ...`, which runs inside a sandbox and
// prints what it finds there. Probes take the same system call filter as
// sessions (D-035), so --check reports what a session gets.
func ProbeMain(args []string, insideBinary string) int {
	if len(args) > 0 && args[0] == "--filter" {
		if err := sysfilter.Install(sysfilter.Options{}); err != nil {
			fmt.Fprintln(os.Stderr, "gitbox __probe:", err)
			return 1
		}
		args = args[1:]
	}
	if err := json.NewEncoder(os.Stdout).Encode(Collect(args, insideBinary)); err != nil {
		return 1
	}
	return 0
}

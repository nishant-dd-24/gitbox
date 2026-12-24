package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// installedIn is where programs are that only an administrator can
// change. Tests replace it.
var installedIn = func() (string, error) {
	return winsys.MachineString(`SOFTWARE\Microsoft\Windows\CurrentVersion`, "ProgramFilesDir")
}

// program is this program's file. Tests replace it.
var program = os.Executable

// machineFile is the configuration beside gitbox.exe, "" unless it is
// installed in Program Files: anywhere else, whoever used the shared
// account before could have written it.
func machineFile() string {
	self, err := program()
	if err != nil {
		return ""
	}
	programs, err := installedIn()
	if err != nil || programs == "" {
		return ""
	}
	under := winsys.UpperName(filepath.Clean(programs)) + `\`
	if !strings.HasPrefix(winsys.UpperName(self), under) {
		return ""
	}
	return filepath.Join(filepath.Dir(self), "config.json")
}

package auth

import (
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// secretMemory maps one page of its own for a secret. Windows Error
// Reporting leaves the page out of its reports (F-W11). A full dump that
// another program takes still holds it: only the courier's own access
// rights prevent that (WINDOWS.md §6.1).
func secretMemory() (mem []byte, locked bool, err error) {
	mem, err = winsys.AllocPages(syscall.Getpagesize())
	if err != nil {
		return nil, false, err
	}
	if err := winsys.ExcludeFromReports(mem); err != nil {
		_ = winsys.FreePages(mem)
		return nil, false, err
	}
	return mem, winsys.LockPages(mem) == nil, nil
}

func freeSecretMemory(mem []byte, locked bool) error {
	if locked {
		_ = winsys.UnlockPages(mem)
	}
	_ = winsys.IncludeInReports(mem)
	return winsys.FreePages(mem)
}

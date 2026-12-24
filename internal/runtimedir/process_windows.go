package runtimedir

import (
	"errors"
	"syscall"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// ProcessStart returns when pid started, in units of 100 nanoseconds
// since 1601.
func ProcessStart(pid int) (uint64, error) {
	h, err := syscall.OpenProcess(winsys.ProcessQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(h)
	return processStart(h)
}

func processStart(h syscall.Handle) (uint64, error) {
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

// ProcessRunning reports whether pid is still the process that started at
// start and has not exited. A process that may not be looked at counts as
// running: Gitbox closes its own processes to others (WINDOWS.md §6.1),
// and a live session must never be taken for a dead one.
func ProcessRunning(pid int, start uint64) bool {
	h, err := syscall.OpenProcess(winsys.ProcessQueryLimitedInformation|winsys.Synchronize, false, uint32(pid))
	if err != nil {
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(h)
	if got, err := processStart(h); err != nil || got != start {
		return false
	}
	// Windows keeps an exited process for as long as somebody has it open.
	e, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && e == syscall.WAIT_TIMEOUT
}

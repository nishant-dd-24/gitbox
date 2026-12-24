package web

import (
	"errors"
	"syscall"
)

// portInUse: Windows answers "address in use", or "access denied" when
// the other program may not share its port.
func portInUse(err error) bool {
	const wsaEACCES, wsaEADDRINUSE = syscall.Errno(10013), syscall.Errno(10048)
	return errors.Is(err, wsaEADDRINUSE) || errors.Is(err, wsaEACCES)
}

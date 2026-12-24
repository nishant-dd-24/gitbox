//go:build !windows

package auth

import "syscall"

// secretMemory maps one page of its own for a secret.
func secretMemory() (mem []byte, locked bool, err error) {
	mem, err = syscall.Mmap(-1, 0, syscall.Getpagesize(), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		return nil, false, err
	}
	// MADV_DONTDUMP keeps it out of core dumps even if dumping is enabled.
	_ = syscall.Madvise(mem, 16 /* MADV_DONTDUMP */)
	return mem, syscall.Mlock(mem) == nil, nil
}

func freeSecretMemory(mem []byte, locked bool) error {
	if locked {
		_ = syscall.Munlock(mem)
	}
	return syscall.Munmap(mem)
}

//go:build !windows

package runtimedir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	tmpfsMagic = 0x01021994
	ramfsMagic = 0x858458f6
)

// shmParent and memoryBacked are replaced in tests.
var (
	shmParent    = "/dev/shm"
	memoryBacked = IsMemoryBacked
)

// IsMemoryBacked reports whether path lives on tmpfs or ramfs.
func IsMemoryBacked(path string) (bool, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false, err
	}
	return st.Type == tmpfsMagic || st.Type == ramfsMagic, nil
}

// checkMemory refuses a session directory that is not in memory.
func checkMemory(p string) error {
	if mem, err := IsMemoryBacked(p); err != nil || !mem {
		return fmt.Errorf("%s is not memory-backed", p)
	}
	return nil
}

// Base returns the base directory for session runtime dirs, creating it if
// needed. Order: $XDG_RUNTIME_DIR/gitbox, then /dev/shm/gitbox-<uid>. Each
// candidate must be memory-backed and private; otherwise Base fails closed.
// The returned candidates explain the choice.
func Base() (string, []Candidate, error) {
	var cands []Candidate
	try := func(parent, name string, parentMustBePrivate bool) (string, bool) {
		if parent == "" {
			return "", false
		}
		if parentMustBePrivate {
			if err := checkPrivateDir(parent); err != nil {
				cands = append(cands, Candidate{parent, err.Error()})
				return "", false
			}
		}
		mem, err := memoryBacked(parent)
		if err != nil {
			cands = append(cands, Candidate{parent, err.Error()})
			return "", false
		}
		if !mem {
			cands = append(cands, Candidate{parent, "not on tmpfs/ramfs"})
			return "", false
		}
		p := filepath.Join(parent, name)
		if err := ensurePrivateDir(p); err != nil {
			cands = append(cands, Candidate{p, err.Error()})
			return "", false
		}
		cands = append(cands, Candidate{p, ""})
		return p, true
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" && filepath.IsAbs(x) {
		if p, ok := try(x, "gitbox", true); ok {
			return p, cands, nil
		}
	} else {
		cands = append(cands, Candidate{"$XDG_RUNTIME_DIR", "not set"})
	}
	if p, ok := try(shmParent, "gitbox-"+strconv.Itoa(os.Getuid()), false); ok {
		return p, cands, nil
	}
	return "", cands, errors.New("no private memory-backed directory available for session state")
}

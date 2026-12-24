//go:build !windows

package session

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
)

// setupCgroup creates the session cgroup with the configured limits in
// the caller's delegated cgroup (DESIGN §9). The CLI re-executes under a
// systemd user scope first when the current cgroup is not delegated.
func setupCgroup(id string, lim config.Limits, log *logx.Logger) (*cgroup.Session, error) {
	info, err := cgroup.Discover()
	if err != nil {
		return nil, err
	}
	if info.Mount == "" {
		return nil, fmt.Errorf("no cgroup v2 hierarchy is mounted")
	}
	if !info.Usable() {
		return nil, fmt.Errorf("cgroup %s is not delegated to you, or holds other processes", info.Path)
	}
	if err := cgroup.Prepare(info.Dir); err != nil {
		return nil, err
	}
	cg, err := cgroup.Create(info.Dir, id, cgroup.Limits{
		MemoryBytes: int64(lim.MemoryMiB) << 20,
		Pids:        lim.Pids,
		CPUs:        lim.CPUs,
	})
	if err != nil {
		return nil, err
	}
	cg.Hier = filepath.Join(info.Path, filepath.Base(cg.Path))
	log.Infof("cgroup %s: memory %d MiB, %d processes, %.2g CPUs", cg.Hier, lim.MemoryMiB, lim.Pids, lim.CPUs)
	return cg, nil
}

// removeCgroup kills anything left in the session cgroup, waits until it
// is empty and removes it.
func removeCgroup(cg *cgroup.Session) error {
	if err := cg.Kill(); err != nil {
		return err
	}
	if err := cg.WaitEmpty(5 * time.Second); err != nil {
		return err
	}
	return cg.Remove()
}

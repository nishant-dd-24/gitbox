//go:build !windows

package container

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var staleSessionRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

// RemoveStale removes the containers of a session whose supervisor is
// gone (D-034 k): a container started by `docker run` or `podman run`
// keeps running when the supervisor is killed, with the workspace
// mounted. It matches only the names Gitbox gives, gitbox-<session> and
// the lister's gitbox-<session>-listN, that also carry Gitbox's session
// label, removes them with the engine and checks that none is left. It
// talks only to a local engine, as sessions do. run is the engine runner
// (Exec outside tests); getenv reads the environment.
func RemoveStale(ctx context.Context, kind, session string, run Runner, getenv func(string) string) (removed int, err error) {
	if kind != Docker && kind != Podman {
		return 0, fmt.Errorf("not a container engine: %q", kind)
	}
	if !staleSessionRe.MatchString(session) {
		return 0, fmt.Errorf("bad session id %q", session)
	}
	path, err := lookPath(kind)
	if err != nil {
		return 0, fmt.Errorf("%s is not installed, so a container of session %s may still be running", kind, session)
	}
	b := &Backend{Kind: kind, Getenv: getenv, Run: run}
	if err := b.checkLocal(ctx, path); err != nil {
		return 0, err
	}
	ids, err := staleContainers(ctx, run, path, session)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	if _, err := run(ctx, path, append([]string{"rm", "--force"}, ids...)...); err != nil {
		return 0, fmt.Errorf("removing container %s: %v", strings.Join(ids, " "), err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		left, err := staleContainers(ctx, run, path, session)
		if err == nil && len(left) == 0 {
			return len(ids), nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if err == nil {
				err = fmt.Errorf("container %s still exists", strings.Join(left, " "))
			}
			return 0, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// staleContainers lists the engine ids of session's containers.
func staleContainers(ctx context.Context, run Runner, path, session string) ([]string, error) {
	out, err := run(ctx, path, "ps", "--all", "--no-trunc",
		"--filter", "label=io.gitbox.session",
		"--filter", "name=gitbox-"+session,
		"--format", "{{.ID}} {{.Names}}")
	if err != nil {
		return nil, fmt.Errorf("listing containers: %v", err)
	}
	name := regexp.MustCompile(`^/?gitbox-` + session + `(-list[0-9]+)?$`)
	idRe := regexp.MustCompile(`^[a-f0-9]{12,64}$`)
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !idRe.MatchString(f[0]) || !name.MatchString(f[1]) {
			continue
		}
		ids = append(ids, f[0])
	}
	return ids, nil
}

// RemoveStale implements backend.StaleRemover.
func (b *Backend) RemoveStale(ctx context.Context, session string) error {
	_, err := RemoveStale(ctx, b.Kind, session, b.Run, b.Getenv)
	return err
}

var lookPath = exec.LookPath

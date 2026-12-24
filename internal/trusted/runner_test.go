//go:build !windows

package trusted

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

var (
	selfOnce sync.Once
	selfBin  string
	selfErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if selfBin != "" {
		os.RemoveAll(filepath.Dir(selfBin))
	}
	os.Exit(code)
}

// gitboxBinary is $GITBOX_BIN, or a gitbox built once for these tests.
func gitboxBinary(t *testing.T) string {
	t.Helper()
	if b := os.Getenv("GITBOX_BIN"); b != "" {
		return b
	}
	selfOnce.Do(func() {
		goTool, err := exec.LookPath("go")
		if err != nil {
			selfErr = err
			return
		}
		dir, err := os.MkdirTemp("", "gitbox-native-test")
		if err != nil {
			selfErr = err
			return
		}
		selfBin = filepath.Join(dir, "gitbox")
		c := exec.Command(goTool, "build", "-o", selfBin, "github.com/nishant-dd-24/gitbox/cmd/gitbox")
		c.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := c.CombinedOutput(); err != nil {
			selfErr = errors.New(string(out))
		}
	})
	if selfErr != nil {
		t.Skipf("no gitbox binary: %v", selfErr)
	}
	return selfBin
}

func nativeRepo(t *testing.T) (*Native, string) {
	t.Helper()
	dir := newRepo(t, filepath.Join(t.TempDir(), "app"))
	hostGit(t, dir, "checkout", "-q", "-b", "main")
	commit(t, dir, "a.txt")
	r, err := Open(dir, Places{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return &Native{Repo: r, Self: gitboxBinary(t)}, dir
}

func request(t *testing.T, r gitop.Request) []byte {
	t.Helper()
	r.Version = gitop.Version
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func result(t *testing.T, b []byte) *gitop.Result {
	t.Helper()
	var res gitop.Result
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return &res
}

func TestNativeStatus(t *testing.T) {
	n, dir := nativeRepo(t)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	// Git's location overrides in the user's environment do not move the
	// local step to another repository.
	other := newRepo(t, filepath.Join(t.TempDir(), "other"))
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "status.showUntrackedFiles")
	t.Setenv("GIT_CONFIG_VALUE_0", "no")
	out, err := n.Run(context.Background(), "status", request(t, gitop.Request{Op: gitop.OpStatus}), false, false)
	if err != nil {
		t.Fatal(err)
	}
	res := result(t, out)
	if res.Error != nil || res.Status == nil || res.Status.Branch != "main" || res.Status.Head == "" {
		t.Fatalf("%s", out)
	}
	if !strings.Contains(string(out), "b.txt") {
		t.Fatalf("the untracked file is missing, so a GIT_CONFIG_* override reached git: %s", out)
	}
}

func TestNativeRefusals(t *testing.T) {
	ctx := context.Background()
	n, dir := nativeRepo(t)
	head := hostGit(t, dir, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	save := request(t, gitop.Request{Op: gitop.OpCommit, Message: "b", Paths: []string{"b.txt"}})

	if _, err := n.Run(ctx, "upload", request(t, gitop.Request{Op: gitop.OpPush, Branch: "main"}), false, true); !errors.Is(err, ErrNetworkStep) {
		t.Fatalf("network: %v", err)
	}
	if _, err := n.Run(ctx, "save", save, true, false); !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("write without a snapshot: %v", err)
	}
	n.BeforeWrite = func(context.Context, string) error { return errors.New("disk full") }
	if _, err := n.Run(ctx, "save", save, true, false); !errors.Is(err, ErrNoSnapshot) || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("failed snapshot: %v", err)
	}
	n.BeforeWrite = func(context.Context, string) error { return nil }
	lock := filepath.Join(dir, ".git", "index.lock")
	os.WriteFile(lock, nil, 0o600)
	var le *LockedError
	if _, err := n.Run(ctx, "save", save, true, false); !errors.As(err, &le) {
		t.Fatalf("Git lock: %v", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("Gitbox removed Git's lock file")
	}
	os.Remove(lock)
	if got := hostGit(t, dir, "rev-parse", "HEAD"); got != head {
		t.Fatal("a refused operation changed the repository")
	}
	os.Rename(dir, dir+".moved")
	if _, err := n.Run(ctx, "status", request(t, gitop.Request{Op: gitop.OpStatus}), false, false); err == nil || !strings.Contains(err.Error(), "moved or replaced") {
		t.Fatalf("moved: %v", err)
	}
}

// TestNativeWriteRunsHooksWithoutLeakedDescriptors: a local step runs the
// user's own hooks (D-072), and a descriptor the supervisor holds without
// close-on-exec does not reach them.
func TestNativeWriteRunsHooksWithoutLeakedDescriptors(t *testing.T) {
	ctx := context.Background()
	n, dir := nativeRepo(t)
	snaps := 0
	n.BeforeWrite = func(context.Context, string) error { snaps++; return nil }
	fd, err := syscall.Open(filepath.Join(dir, "a.txt"), syscall.O_RDONLY, 0) // no O_CLOEXEC
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	mark := filepath.Join(t.TempDir(), "hook-saw")
	hook := "#!/bin/sh\nif [ -e /proc/$$/fd/" + strconv.Itoa(fd) + " ]; then echo leaked > " + mark + "; else echo clean > " + mark + "; fi\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "pre-commit"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	out, err := n.Run(ctx, "save", request(t, gitop.Request{Op: gitop.OpCommit, Message: "b", Paths: []string{"b.txt"},
		Identity: &gitop.Identity{Name: "t", Email: "t@example.com"}}), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res := result(t, out); res.Error != nil || res.Commit == nil {
		t.Fatalf("%s", out)
	}
	if snaps != 1 {
		t.Fatalf("%d snapshots before one write", snaps)
	}
	saw, err := os.ReadFile(mark)
	if err != nil {
		t.Fatal("the user's pre-commit hook did not run")
	}
	if strings.TrimSpace(string(saw)) != "clean" {
		t.Fatalf("the hook saw descriptor %d", fd)
	}
}

func TestNativeEnv(t *testing.T) {
	in := []string{"HOME=/h", "GIT_DIR=/x", "GIT_CONFIG_KEY_3=a", "GIT_CONFIG_VALUE_3=b", "GIT_CONFIG_GLOBAL=/h/.gitconfig",
		"GIT_INDEX_FILE=/i", "GIT_AUTHOR_NAME=me", "PATH=/bin", "GIT_CONFIG_PARAMETERS='x'"}
	got := strings.Join(NativeEnv(in), " ")
	if got != "HOME=/h GIT_CONFIG_GLOBAL=/h/.gitconfig GIT_AUTHOR_NAME=me PATH=/bin" {
		t.Fatalf("%s", got)
	}
}

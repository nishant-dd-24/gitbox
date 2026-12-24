//go:build !windows

package container

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const staleID = "0123456789abcdef"

type staleEngine struct {
	calls []string
	ps    []string // successive answers to ps
	rmErr error
}

func (f *staleEngine) run(_ context.Context, bin string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "ps":
		if len(f.ps) == 0 {
			return nil, nil
		}
		out := f.ps[0]
		if len(f.ps) > 1 {
			f.ps = f.ps[1:]
		}
		return []byte(out), nil
	case "rm":
		return nil, f.rmErr
	case "context":
		return []byte("unix:///run/user/1000/docker.sock\n"), nil
	}
	return nil, errors.New("unexpected " + args[0])
}

func noEnv(string) string { return "" }

func withEngine(t *testing.T) {
	saved := lookPath
	lookPath = func(k string) (string, error) { return "/usr/bin/" + k, nil }
	t.Cleanup(func() { lookPath = saved })
}

func TestRemoveStale(t *testing.T) {
	withEngine(t)
	a := strings.Repeat("a", 64)
	b := strings.Repeat("b", 64)
	c := strings.Repeat("c", 64)
	f := &staleEngine{ps: []string{
		a + " gitbox-" + staleID + "\n" +
			b + " gitbox-" + staleID + "-list3\n" +
			c + " gitbox-" + staleID + "x\n" + // another name that only starts the same
			"zz gitbox-" + staleID + "\n", // not an engine id
		"",
	}}
	n, err := RemoveStale(context.Background(), Podman, staleID, f.run, noEnv)
	if err != nil || n != 2 {
		t.Fatalf("%d %v %q", n, err, f.calls)
	}
	if !strings.Contains(f.calls[0], "--filter label=io.gitbox.session --filter name=gitbox-"+staleID) {
		t.Fatalf("ps without the label and name filters: %q", f.calls[0])
	}
	if f.calls[1] != "rm --force "+a+" "+b {
		t.Fatalf("rm %q", f.calls[1])
	}
}

func TestRemoveStaleNothing(t *testing.T) {
	withEngine(t)
	f := &staleEngine{}
	if n, err := RemoveStale(context.Background(), Docker, staleID, f.run, noEnv); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "rm") {
			t.Fatal("rm with nothing to remove")
		}
	}
}

func TestRemoveStaleRefuses(t *testing.T) {
	withEngine(t)
	f := &staleEngine{}
	if _, err := RemoveStale(context.Background(), "lxc", staleID, f.run, noEnv); err == nil {
		t.Fatal("not an engine accepted")
	}
	if _, err := RemoveStale(context.Background(), Podman, "x;rm", f.run, noEnv); err == nil {
		t.Fatal("bad id accepted")
	}
	remote := func(k string) string {
		if k == "CONTAINER_HOST" {
			return "ssh://elsewhere"
		}
		return ""
	}
	if _, err := RemoveStale(context.Background(), Podman, staleID, f.run, remote); err == nil {
		t.Fatal("remote engine used")
	}
	if len(f.calls) != 0 {
		t.Fatalf("engine called: %q", f.calls)
	}
	// A container that stays is an error, so its runtime directory is kept.
	id := strings.Repeat("d", 64)
	f = &staleEngine{ps: []string{id + " gitbox-" + staleID}, rmErr: errors.New("no such container")}
	if _, err := RemoveStale(context.Background(), Podman, staleID, f.run, noEnv); err == nil {
		t.Fatal("failed rm reported as success")
	}
}

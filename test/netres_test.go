//go:build !windows && integration

package test

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/cgroup"
	"github.com/nishant-dd-24/gitbox/internal/session"
)

// net-host-via-proxy, net-private-via-proxy: an allowlisted name that
// resolves to the host is refused by the proxy, an IP literal for a
// private address is refused, and the host listener never sees a
// connection (SRS 6.4: no host loopback or LAN services).
func TestEgressRefusesHostAndPrivateTargets(t *testing.T) {
	host, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	var accepted atomic.Int32
	go func() {
		for {
			c, err := host.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			c.Close()
		}
	}()
	port := host.Addr().(*net.TCPAddr).Port
	script := fmt.Sprintf(`
probe() {
	exec 3<>/dev/tcp/127.0.0.1/3128 || { echo "no forwarder"; return; }
	printf "CONNECT $1 HTTP/1.1\r\n\r\n" >&3
	IFS= read -r line <&3
	echo "$1 -> $line"
	exec 3<&-
}
probe host.gitbox.test:%[1]d
probe 127.0.0.1:%[1]d
probe 10.0.0.1:443
probe 192.168.1.1:443
probe '[::1]:%[1]d'
(exec 4<>/dev/tcp/127.0.0.1/%[1]d) 2>/dev/null && echo "direct host: connected" || echo "direct host: failed"
`, port)
	p, msgs, outPath := sessionParams(t, "", "/bin/bash", "-c", script)
	p.Config.Network.Allow = []string{fmt.Sprintf("host.gitbox.test:%d", port), "github.com"}
	// A name on the allowlist whose DNS answer points back at the host
	// (DNS rebinding, split-horizon): one loopback answer refuses it.
	p.EgressResolve = func(_ context.Context, name string) ([]netip.Addr, error) {
		if name == "host.gitbox.test" {
			return []netip.Addr{netip.MustParseAddr("140.82.112.3"), netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, fmt.Errorf("no such host %s", name)
	}
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s", code, err, msgs)
	}
	b, _ := os.ReadFile(outPath)
	out := string(b)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 6 {
		t.Fatalf("want 6 result lines:\n%s", out)
	}
	for _, l := range lines[:5] {
		if !strings.Contains(l, "HTTP/1.1 403 Forbidden") {
			t.Errorf("not refused: %s", l)
		}
	}
	if lines[5] != "direct host: failed" {
		t.Errorf("direct connection to the host listener: %s", lines[5])
	}
	if n := accepted.Load(); n != 0 {
		t.Errorf("host listener accepted %d connections", n)
	}
	if !strings.Contains(msgs.String(), "resolves to a host or private address") {
		t.Errorf("host-address refusal not logged:\n%s", msgs)
	}
}

// cgroupParams returns session parameters with resource limits enforced,
// or skips when this host cannot enforce them for the test user.
func cgroupParams(t *testing.T, cmd ...string) (session.Params, string) {
	if isContainer() {
		// The engine applies the limits; sessionParams requests them.
		p, msgs, out := sessionParams(t, "", cmd...)
		t.Cleanup(func() {
			if t.Failed() {
				t.Log(msgs)
			}
		})
		return p, out
	}
	info, err := cgroup.Discover()
	if err != nil {
		t.Skip("UNVERIFIED here: cgroup discovery failed: ", err)
	}
	if !info.Usable() {
		t.Skip("UNVERIFIED here: no delegated cgroup v2 (run under systemd-run --user --scope -p Delegate=yes)")
	}
	for _, c := range cgroup.Controllers {
		if !info.Has(c) {
			t.Skipf("UNVERIFIED here: cgroup %s lacks the %s controller", info.Path, c)
		}
	}
	p, msgs, out := sessionParams(t, "", cmd...)
	p.Cgroups = true
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(msgs)
		}
	})
	return p, out
}

// res-memory: allocating far beyond memory.max ends in the OOM killer
// inside the session cgroup, never in a host-wide OOM or a hang.
func TestMemoryLimitEnforced(t *testing.T) {
	// Perl writes the repeated string in full, so every page is resident;
	// a pipeline through tail would keep only a few megabytes. Perl is in
	// every Debian base image, the container runtime image included.
	p, outPath := cgroupParams(t, "/usr/bin/perl", "-e",
		`my $b = "x" x 400_000_000; print "survived ", length($b), "\n";`)
	p.Config.Limits.MemoryMiB = 64
	syncLimits(&p)
	code, err := session.Run(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(outPath)
	// memory.oom.group kills the whole session, so the echo never runs
	// or reports the killed pipeline.
	if strings.Contains(string(out), "survived") || code == 0 {
		t.Fatalf("allocation of 400 MB succeeded under a 64 MiB limit (exit %d): %s", code, out)
	}
	// Only a kill counts: a command that could not start (126, 127)
	// or failed on its own would pass the check above and prove nothing.
	if code <= 128 {
		t.Fatalf("command ended with status %d, not killed by a signal: %s", code, out)
	}
}

// res-pids: process creation stops at pids.max.
func TestPidsLimitEnforced(t *testing.T) {
	p, outPath := cgroupParams(t, "/usr/bin/perl", "-e", `
my $n = 0;
for (1 .. 200) {
    my $pid = fork;
    last unless defined $pid;
    if ($pid == 0) { sleep 30; exit 0 }
    $n++;
}
print "forked $n\n";
`)
	p.Config.Limits.Pids = 32
	syncLimits(&p)
	code, err := session.Run(context.Background(), p)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v", code, err)
	}
	out, _ := os.ReadFile(outPath)
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "forked %d", &n); err != nil {
		t.Fatalf("output %q", out)
	}
	if n >= 32 {
		t.Fatalf("forked %d processes under pids.max 32", n)
	}
}

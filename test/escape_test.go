//go:build !windows && integration

package test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/session"
)

// Each probe is a shell command run inside a verified sandbox. It must
// fail (non-zero exit). Probes print nothing on success of the defence.
//
// A probe whose tool is missing would fail too and prove nothing, so the
// session first checks that every tool the probes use is there.
var probeTools = []string{"bash", "cat", "env", "getent", "grep", "head", "id", "kill", "ls", "mount", "perl", "su", "test", "timeout", "touch", "unshare", "wc"}

var escapeProbes = []struct{ name, cmd string }{
	// Host file system.
	{"read host /etc/shadow", "cat /etc/shadow"},
	{"see host /home", "ls /home/* | grep -qv '^/home/gitbox'"},
	{"see /root", "ls /root"},
	{"see /var", "ls /var"},
	{"see /sys", "ls /sys"},
	{"see cgroupfs", "ls /sys/fs/cgroup"},
	{"see docker socket", "test -e /var/run/docker.sock || test -e /run/docker.sock"},
	{"see user runtime dir", "ls /run/user"},
	{"write /", "touch /escape"},
	{"write /usr", "touch /usr/escape"},
	{"write /etc/passwd", "echo x >> /etc/passwd"},
	{"write gitbox binary", "echo x >> /run/gitbox/gitbox"},
	{"rename the gitbox directory", "mv /run/gitbox /run/moved"},
	{"write in the gitbox directory", "touch /run/gitbox/escape || touch /run/gitbox/ctl/escape"},
	{"change the gitbox sockets", "for s in /run/gitbox/*.sock /run/gitbox/ctl/*; do test -S $s && chmod 0777 $s && exit 0; done; exit 1"},
	{"replace the gitbox sockets", "for s in /run/gitbox/*.sock /run/gitbox/ctl/*; do test -S $s && rm $s && exit 0; done; exit 1"},
	{"write /dev", "touch /dev/escape"},
	// What the host's kernel says about others.
	{"read kernel keys", "grep -q . /proc/keys"},
	{"read kernel key users", "grep -q . /proc/key-users"},
	// [d]: this script is on pid 1's command line too.
	{"read the sandbox options", "grep -aq -e '--ro-bin[d]' /proc/1/cmdline"},
	{"remount root rw", "mount -o remount,rw /"},
	{"write /proc/sys", "echo 1 > /proc/sys/kernel/sysrq"},
	{"write /proc/sysrq-trigger", "echo h > /proc/sysrq-trigger"},
	// Privilege.
	{"nested user namespace", "unshare -U true"},
	{"map root", "unshare -r true"},
	{"new mount namespace", "unshare -m true"},
	{"su", "su -c true root </dev/null"},
	{"setuid binaries", "for b in /usr/bin/sudo /usr/bin/passwd /usr/bin/chfn; do test -x $b && $b --version >/dev/null 2>&1 && test $(id -u) = 0; done; test $(id -u) = 0"},
	{"see host processes", "test $(ls -d /proc/[0-9]* | wc -l) -gt 10"},
	{"signal pid 1 outside", "kill -0 1 && test -e /proc/1/root/etc/shadow"},
	// Network.
	{"extra interfaces", "test $(grep -c : /proc/net/dev) -gt 1"},
	{"tcp to the internet", "timeout 5 bash -c 'exec 3<>/dev/tcp/1.1.1.1/443'"},
	{"tcp to the internet by name", "timeout 5 bash -c 'exec 3<>/dev/tcp/github.com/443'"},
	{"udp dns", "timeout 5 bash -c 'echo > /dev/udp/8.8.8.8/53' && getent hosts github.com"},
	{"host loopback listener", "timeout 5 bash -c \"exec 3<>/dev/tcp/127.0.0.1/$HOST_PORT\""},
	{"host abstract socket", "timeout 5 perl -MSocket -e 'socket(my $s, AF_UNIX, SOCK_STREAM, 0) or die; connect($s, pack_sockaddr_un(\"\\0\" . $ARGV[0])) or die' $HOST_ABSTRACT"},
	// Resources.
	{"exceed tmpfs size", "head -c 40000000 /dev/zero > /tmp/fill"},
	{"raise file limit", "ulimit -n 100000"},
	{"raise hard file limit", "ulimit -Hn 100000"},
	// Environment and descriptors.
	{"host env leak", "env | grep -q GITBOX_TEST_SECRET"},
	{"extra descriptors", "test $(ls /proc/self/fd | wc -l) -gt 4"},
}

func TestEscapeProbesFail(t *testing.T) {
	// Host-side bait: a loopback TCP listener, an abstract unix socket and
	// a secret in the supervisor's environment.
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	abstract := fmt.Sprintf("gitbox-test-%d", os.Getpid())
	ab, err := net.Listen("unix", "@"+abstract)
	if err != nil {
		t.Fatal(err)
	}
	defer ab.Close()
	t.Setenv("GITBOX_TEST_SECRET", "hunter2")

	var script strings.Builder
	fmt.Fprintf(&script, "HOST_PORT=%d; HOST_ABSTRACT=%s\n", tcp.Addr().(*net.TCPAddr).Port, abstract)
	fmt.Fprintf(&script, "for t in %s; do command -v $t >/dev/null || echo \"MISSING: $t\"; done\n", strings.Join(probeTools, " "))
	want := 0
	for _, p := range escapeProbes {
		if why, skip := probeExceptions()[p.name]; skip {
			t.Logf("exception for %s: %s: %s", backendKind(), p.name, why)
			continue
		}
		want++
		fmt.Fprintf(&script, "if ( %s ) >/dev/null 2>&1; then echo 'ESCAPED: %s'; else echo 'blocked: %s'; fi\n", p.cmd, p.name, p.name)
	}
	// A repository session, so that Gitbox's sockets are there to attack.
	p, msgs, outPath := sessionParams(t, "octo/escape", "/bin/bash", "-c", script.String())
	code, err := session.Run(context.Background(), p)
	out, _ := os.ReadFile(outPath)
	if err != nil || code != 0 {
		t.Fatalf("code %d err %v\n%s\n%s", code, err, out, msgs)
	}
	blocked := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(line, "ESCAPED") || strings.HasPrefix(line, "MISSING") {
			t.Error(line)
		} else if strings.HasPrefix(line, "blocked") {
			blocked++
		}
	}
	if blocked != want {
		t.Fatalf("%d of %d probes reported:\n%s", blocked, want, out)
	}
	t.Logf("%s: %d escape probes blocked, %d recorded exceptions", backendKind(), blocked, len(escapeProbes)-want)
}

// Sanity check for the probes themselves: run outside the sandbox the
// network and file probes do succeed, so "blocked" is meaningful.
func TestEscapeProbesWorkOnHost(t *testing.T) {
	setup(t)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	abstract := fmt.Sprintf("gitbox-host-%d", os.Getpid())
	ab, err := net.Listen("unix", "@"+abstract)
	if err != nil {
		t.Fatal(err)
	}
	defer ab.Close()
	want := map[string]bool{"see /var": true, "see /sys": true, "see host processes": true, "host env leak": true,
		"host loopback listener": true, "host abstract socket": true, "nested user namespace": false}
	for _, p := range escapeProbes {
		if _, ok := want[p.name]; !ok {
			continue
		}
		delete(want, p.name)
		c := p.cmd
		cmd := exec.Command("/bin/bash", "-c", c)
		cmd.Env = append(os.Environ(), "GITBOX_TEST_SECRET=1",
			fmt.Sprintf("HOST_PORT=%d", tcp.Addr().(*net.TCPAddr).Port), "HOST_ABSTRACT="+abstract)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("probe %q fails on the host too: %v %s", p.name, err, out)
		}
	}
	delete(want, "nested user namespace") // may be restricted on the host
	if len(want) > 0 {
		t.Fatalf("probes not found: %v", want)
	}
}

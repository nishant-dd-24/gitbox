//go:build !windows

package sysfilter

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The filter cannot be removed, so it is installed in a child copy of
// the test binary.
func TestMain(m *testing.M) {
	switch os.Getenv("GITBOX_TEST_SYSFILTER") {
	case "1":
		os.Exit(child())
	case "debugging":
		os.Exit(debugChild())
	}
	os.Exit(m.Run())
}

func fail(msg string) int {
	os.Stderr.WriteString(msg + "\n")
	return 1
}

const keyctlGetKeyringID, keySpecSessionKeyring = 0, ^uintptr(2) // -3

func child() int {
	t, _ := current()
	if err := Install(Options{}); err != nil {
		return fail(err.Error())
	}
	if want, _ := Hash(Options{}); Installed() != want {
		return fail("Installed() = " + Installed() + ", want " + want)
	}
	// unshare(CLONE_NEWUSER) from a multithreaded process fails with
	// EINVAL without the filter, so EPERM shows the filter answered.
	if _, _, e := syscall.RawSyscall(syscall.SYS_UNSHARE, syscall.CLONE_NEWUSER, 0, 0); e != syscall.EPERM {
		return fail("unshare(CLONE_NEWUSER): " + e.Error())
	}
	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
	if err := cmd.Run(); err == nil {
		return fail("clone with CLONE_NEWUSER succeeded")
	}
	// keyctl works unfiltered (see TestBaseline), so EPERM is the filter.
	if _, _, e := syscall.RawSyscall(syscall.SYS_KEYCTL, keyctlGetKeyringID, keySpecSessionKeyring, 0); e != syscall.EPERM {
		return fail("keyctl: " + e.Error())
	}
	if _, _, e := syscall.RawSyscall(uintptr(t.clone3), 0, 0, 0); e != syscall.ENOSYS {
		return fail("clone3: " + e.Error())
	}
	if _, _, e := syscall.RawSyscall(425, 1, 0, 0); e != syscall.ENOSYS {
		return fail("io_uring_setup: " + e.Error())
	}
	for name, got := range Probe() {
		if got != Expected[name] {
			return fail("probe " + name + ": " + got + ", want " + Expected[name])
		}
	}
	return stillWorks(t)
}

// debugChild installs the filter with debugging allowed: ptrace and
// process_vm_* reach the kernel, everything else is as by default.
func debugChild() int {
	t, _ := current()
	o := Options{Debugging: true}
	if err := Install(o); err != nil {
		return fail(err.Error())
	}
	if want, _ := Hash(o); Installed() != want {
		return fail("Installed() = " + Installed() + ", want " + want)
	}
	want := ExpectedFor(o)
	got := Probe()
	for name := range want {
		if got[name] != want[name] {
			return fail("probe " + name + ": " + got[name] + ", want " + want[name])
		}
	}
	for _, name := range t.debug {
		if got[name] == "EPERM" {
			return fail(name + " refused with debugging allowed")
		}
	}
	return stillWorks(t)
}

// stillWorks checks what the filter must leave alone.
func stillWorks(t table) int {
	if err := exec.Command("/bin/true").Run(); err != nil {
		return fail("plain child: " + err.Error())
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_UNSHARE, 0, 0, 0); e != 0 {
		return fail("unshare(0): " + e.Error())
	}
	// A persona query and the default persona pass.
	if _, _, e := syscall.RawSyscall(uintptr(t.personality), personaQuery, 0, 0); e != 0 {
		return fail("personality(query): " + e.Error())
	}
	if _, _, e := syscall.RawSyscall(uintptr(t.personality), personaDefault, 0, 0); e != 0 {
		return fail("personality(default): " + e.Error())
	}
	// Other ioctls reach the kernel: EBADF on fd -1, not EPERM.
	if _, _, e := syscall.RawSyscall(uintptr(t.ioctl), ^uintptr(0), syscall.TIOCGWINSZ, 0); e != syscall.EBADF {
		return fail("ioctl(TIOCGWINSZ): " + e.Error())
	}
	// The address families that open here unfiltered still open (the
	// parent lists them: a host may lack IPv6, say).
	for _, f := range strings.Split(os.Getenv("GITBOX_TEST_FAMILIES"), ",") {
		if f == "" {
			continue
		}
		af, _ := strconv.Atoi(f)
		fd, err := openFamily(af)
		if err != nil {
			return fail("socket(" + f + "): " + err.Error())
		}
		syscall.Close(fd)
	}
	return 0
}

func TestInstall(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	var families []string
	for _, af := range []int{syscall.AF_UNIX, syscall.AF_INET, syscall.AF_INET6, syscall.AF_NETLINK} {
		if fd, err := openFamily(af); err == nil {
			syscall.Close(fd)
			families = append(families, strconv.Itoa(af))
		} else {
			t.Logf("address family %d does not open here: %v", af, err)
		}
	}
	for _, mode := range []string{"1", "debugging"} {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), "GITBOX_TEST_SYSFILTER="+mode, "GITBOX_TEST_FAMILIES="+strings.Join(families, ","))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v: %s", mode, err, out)
		}
	}
}

func openFamily(af int) (int, error) {
	if af == syscall.AF_NETLINK {
		return syscall.Socket(af, syscall.SOCK_RAW, syscall.NETLINK_ROUTE)
	}
	return syscall.Socket(af, syscall.SOCK_STREAM, 0)
}

func TestHash(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	a, err := Hash(Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Hash(Options{})
	d, _ := Hash(Options{Debugging: true})
	if a != b || len(a) != 64 {
		t.Errorf("hash not stable: %s %s", a, b)
	}
	if a == d {
		t.Error("debugging does not change the hash")
	}
	if Installed() != "" {
		t.Error("Installed() reports a filter in a process without one")
	}
}

// Without the filter no distinct probe gets the filter's answer, so a
// match in the child is the filter's doing. keyctl may be blocked by the
// host already (some container runtimes do), which only weakens that
// probe.
func TestProbeBaseline(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	all := Probe()
	for _, name := range Distinct {
		got, ok := all[name]
		if !ok {
			t.Errorf("%s not probed", name)
			continue
		}
		if got == Expected[name] {
			if name == "keyctl" {
				t.Logf("keyctl already blocked here: %s", got)
				continue
			}
			t.Errorf("unfiltered %s already answers %s", name, got)
		}
	}
}

func TestProgramShape(t *testing.T) {
	tb, ok := current()
	if !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	p := program(tb, Options{})
	if len(p) > 4096 {
		t.Fatalf("%d instructions", len(p))
	}
	for i, ins := range p {
		if ins.Code&0x07 == 0x05 && (i+1+int(ins.Jt) >= len(p) || i+1+int(ins.Jf) >= len(p)) {
			t.Errorf("instruction %d jumps out of the program", i)
		}
	}
	if last := p[len(p)-1]; last.Code != opRetK || last.K != retAllow {
		t.Errorf("last instruction %+v", last)
	}
	special := []uint32{tb.clone, tb.unshare, tb.clone3, tb.personality, tb.ioctl, tb.socket}
	seen := map[uint32]bool{}
	for _, m := range []map[uint32]string{tb.enosys, tb.deny, tb.debug} {
		for nr := range m {
			if seen[nr] {
				t.Errorf("syscall %d listed twice", nr)
			}
			seen[nr] = true
		}
	}
	for _, nr := range special {
		if seen[nr] {
			t.Errorf("syscall %d is both inspected and listed", nr)
		}
	}
	if d := program(tb, Options{Debugging: true}); len(d) >= len(p) {
		t.Errorf("debugging program has %d instructions, default %d", len(d), len(p))
	}
}

package sysfilter

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
)

// The filter cannot be removed, so it is installed in a child copy of
// the test binary.
func TestMain(m *testing.M) {
	if os.Getenv("GITBOX_TEST_SYSFILTER") == "1" {
		os.Exit(child())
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
	if err := Install(); err != nil {
		return fail(err.Error())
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
	// Everything else still works, children included.
	if err := exec.Command("/bin/true").Run(); err != nil {
		return fail("plain child: " + err.Error())
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_UNSHARE, 0, 0, 0); e != 0 {
		return fail("unshare(0): " + e.Error())
	}
	return 0
}

func TestInstall(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "GITBOX_TEST_SYSFILTER=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// Without the filter no probe gets the filter's answer, so a match in
// the child is the filter's doing. keyctl may be blocked by the host
// already (some container runtimes do), which only weakens that probe.
func TestProbeBaseline(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	for name, got := range Probe() {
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
	p := program(tb)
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
	for nr := range tb.deny {
		if _, dup := tb.enosys[nr]; dup || nr == tb.clone || nr == tb.unshare || nr == tb.clone3 {
			t.Errorf("syscall %d listed twice", nr)
		}
	}
}

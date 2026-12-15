package nouserns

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
	if os.Getenv("GITBOX_TEST_NOUSERNS") == "1" {
		os.Exit(child())
	}
	os.Exit(m.Run())
}

func child() int {
	if err := Install(); err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 2
	}
	// unshare(CLONE_NEWUSER) from a multithreaded process fails with
	// EINVAL without the filter, so EPERM shows the filter answered.
	if _, _, e := syscall.RawSyscall(syscall.SYS_UNSHARE, syscall.CLONE_NEWUSER, 0, 0); e != syscall.EPERM {
		os.Stderr.WriteString("unshare: " + e.Error() + "\n")
		return 3
	}
	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
	if err := cmd.Run(); err == nil {
		os.Stderr.WriteString("clone with CLONE_NEWUSER succeeded\n")
		return 4
	}
	// Everything else still works, children included.
	if err := exec.Command("/bin/true").Run(); err != nil {
		os.Stderr.WriteString("plain child: " + err.Error() + "\n")
		return 5
	}
	return 0
}

func TestInstallBlocksUserNamespaces(t *testing.T) {
	if _, ok := current(); !ok {
		t.Skip("unsupported architecture " + runtime.GOARCH)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "GITBOX_TEST_NOUSERNS=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestProgramShape(t *testing.T) {
	p := program(table{audit: 1, clone: 2, clone3: 3, unshare: 4})
	// Every jump lands inside the program and the last instruction allows.
	for i, ins := range p {
		if ins.Code&0x07 == 0x05 && (i+1+int(ins.Jt) >= len(p) || i+1+int(ins.Jf) >= len(p)) {
			t.Errorf("instruction %d jumps out of the program", i)
		}
	}
	if last := p[len(p)-1]; last.Code != opRetK || last.K != retAllow {
		t.Errorf("last instruction %+v", last)
	}
}

//go:build !windows

package sandboxinit

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const controlHelperEnv = "GITBOX_TEST_CONTROL_DIR"

// TestMain lets the test binary act as a fresh process that places the
// control sockets on descriptors 3–5 before anything else opens a file,
// the way `__init` does at the start of a container.
func TestMain(m *testing.M) {
	if os.Getenv("GITBOX_TEST_SESSION_LEADER") == "1" {
		os.Exit(sessionLeaderHelper())
	}
	if dir := os.Getenv(controlHelperEnv); dir != "" {
		os.Exit(controlHelper(dir, os.Getenv("GITBOX_TEST_CONTROL_PTY") == "1"))
	}
	os.Exit(m.Run())
}

func controlHelper(dir string, ptyMode bool) int {
	if err := connectControl(dir, ptyMode); err != nil {
		os.Stderr.WriteString(err.Error())
		return 2
	}
	b := make([]byte, 1)
	if n, err := syscall.Read(ProceedFD, b); n != 1 || err != nil {
		return 3
	}
	if _, err := syscall.Write(ReportFD, []byte("report:"+string(b))); err != nil {
		return 4
	}
	if !ptyMode {
		// Without a terminal descriptor 5 is /dev/null.
		var st, null syscall.Stat_t
		if syscall.Fstat(PTYFD, &st) != nil || syscall.Stat(os.DevNull, &null) != nil || st.Rdev != null.Rdev {
			return 5
		}
	} else if _, err := syscall.Write(PTYFD, []byte{PTYReady}); err != nil {
		return 6
	}
	return 0
}

// sessionLeaderHelper runs becomeSessionLeader and reports the result.
func sessionLeaderHelper() int {
	if err := becomeSessionLeader(); err != nil {
		os.Stderr.WriteString(err.Error())
		return 2
	}
	sid, _, _ := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0)
	if int(sid) != os.Getpid() || syscall.Getpgrp() != os.Getpid() {
		return 3
	}
	return 0
}

// A container engine's init can start __init as a process group leader
// (Podman's does), which setsid alone refuses; a plain child and a
// session leader must work as well.
func TestBecomeSessionLeader(t *testing.T) {
	for name, attr := range map[string]*syscall.SysProcAttr{
		"group leader":   {Setpgid: true},
		"plain child":    {},
		"session leader": {Setsid: true},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), "GITBOX_TEST_SESSION_LEADER=1")
		cmd.SysProcAttr = attr
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
		}
	}
}

func listen(t *testing.T, dir, name string) *net.UnixListener {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestConnectControl(t *testing.T) {
	for _, ptyMode := range []bool{false, true} {
		dir := t.TempDir()
		lr, lp := listen(t, dir, ReportSocket), listen(t, dir, ProceedSocket)
		var lt *net.UnixListener
		if ptyMode {
			lt = listen(t, dir, PTYSocket)
		}
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), controlHelperEnv+"="+dir)
		if ptyMode {
			cmd.Env = append(cmd.Env, "GITBOX_TEST_CONTROL_PTY=1")
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		report, err := lr.Accept()
		if err != nil {
			t.Fatal(err)
		}
		proceed, err := lp.Accept()
		if err != nil {
			t.Fatal(err)
		}
		var term net.Conn
		if ptyMode {
			if term, err = lt.Accept(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := proceed.Write([]byte{Proceed}); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 16)
		n, _ := report.Read(got)
		if string(got[:n]) != "report:"+string([]byte{Proceed}) {
			t.Errorf("pty=%v: report %q", ptyMode, got[:n])
		}
		if ptyMode {
			b := make([]byte, 1)
			if n, _ := term.Read(b); n != 1 || b[0] != PTYReady {
				t.Errorf("terminal socket: %q", b[:n])
			}
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("pty=%v: %v %s", ptyMode, err, stderr.String())
		}
	}
}

func TestConnectControlMissingSocketFails(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), controlHelperEnv+"="+t.TempDir())
	if err := cmd.Run(); err == nil {
		t.Fatal("connected to sockets that do not exist")
	}
}

func TestConnectControlRefusesOccupiedDescriptor(t *testing.T) {
	dir := t.TempDir()
	lr, lp := listen(t, dir, ReportSocket), listen(t, dir, ProceedSocket)
	go func() {
		for _, l := range []*net.UnixListener{lr, lp} {
			if c, err := l.Accept(); err == nil {
				defer c.Close()
			}
		}
	}()
	held, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), controlHelperEnv+"="+dir)
	cmd.ExtraFiles = []*os.File{held} // occupies descriptor 3
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil || !strings.Contains(stderr.String(), "already in use") {
		t.Fatalf("err %v, stderr %q", err, stderr.String())
	}
}

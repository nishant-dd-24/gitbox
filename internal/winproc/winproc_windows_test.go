package winproc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// The test binary plays the programs that Run starts.
func TestMain(m *testing.M) {
	switch os.Getenv("WINPROC_TEST") {
	case "":
		os.Exit(m.Run())
	case "echo":
		b := make([]byte, 100)
		n, _ := os.Stdin.Read(b)
		fmt.Printf("%s|%s", b[:n], strings.Join(os.Args[1:], "|"))
		os.Exit(7)
	case "parent": // starts a child that would live for a minute, and ends
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "WINPROC_TEST=sleep")
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x8 /* DETACHED_PROCESS */}
		if err := c.Start(); err != nil {
			fmt.Print(err)
			os.Exit(1)
		}
		fmt.Print(c.Process.Pid)
		os.Exit(0)
	case "breakaway": // tries to start a child outside the job
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "WINPROC_TEST=sleep")
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x01000000 /* CREATE_BREAKAWAY_FROM_JOB */}
		fmt.Print(c.Start())
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
	case "handle": // is the handle named in the arguments ours?
		h, _ := strconv.ParseUint(os.Args[1], 10, 64)
		var d syscall.ByHandleFileInformation
		fmt.Print(syscall.GetFileInformationByHandle(syscall.Handle(h), &d) == nil)
	}
	os.Exit(0)
}

func self(t *testing.T, role string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(exe, args...)
	c.Env = append(os.Environ(), "WINPROC_TEST="+role)
	out := &bytes.Buffer{}
	c.Stdout = out
	return c, out
}

func alive(pid int) bool {
	h, err := syscall.OpenProcess(winsys.ProcessQueryLimitedInformation|syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	s, _ := syscall.WaitForSingleObject(h, 0)
	return s == syscall.WAIT_TIMEOUT
}

func TestRun(t *testing.T) {
	args := []string{"a b", `c"d`, `e\`, "", "%PATH%", "ü"}
	c, out := self(t, "echo", args...)
	c.Stdin = strings.NewReader("hello")
	err := Run(context.Background(), c, 0)
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Errorf("exit status: %v", err)
	}
	if want := "hello|" + strings.Join(args, "|"); out.String() != want {
		t.Errorf("got %q, want %q", out, want)
	}
	if err := Run(context.Background(), exec.Command(filepath.Join(t.TempDir(), "none.exe")), 0); err == nil {
		t.Error("a program that is not there ran")
	}
}

// Nothing outlives the step, not even a child that detached itself.
func TestNothingIsLeftRunning(t *testing.T) {
	c, out := self(t, "parent")
	if err := Run(context.Background(), c, 0); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	pid, err := strconv.Atoi(out.String())
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); alive(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("process %d, started by the step, is still running", pid)
		}
	}
	c, out = self(t, "breakaway")
	if err := Run(context.Background(), c, 0); err != nil || !strings.Contains(out.String(), "denied") {
		t.Errorf("leaving the job: %v, %v", out, err)
	}
}

func TestTimeLimit(t *testing.T) {
	c, _ := self(t, "sleep")
	start := time.Now()
	if err := Run(context.Background(), c, 300*time.Millisecond); !errors.Is(err, ErrTimeLimit) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

// The end of the session does not stop a step that has begun, and no
// step begins after it.
func TestCancelDoesNotStopAStep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, out := self(t, "echo", "x")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.Stdin = r
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
		time.Sleep(200 * time.Millisecond)
		w.WriteString("late")
		w.Close()
	}()
	var ee *exec.ExitError
	if err := Run(ctx, c, 0); !errors.As(err, &ee) || ee.ExitCode() != 7 || out.String() != "late|x" {
		t.Errorf("%v %q", err, out)
	}
	c, out = self(t, "echo")
	if err := Run(ctx, c, 0); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Errorf("after the end: %v %q", err, out)
	}
}

// A handle that Gitbox could pass on, because something made it
// inheritable, does not reach the program.
func TestOnlyListedHandles(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "secret"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := syscall.Handle(f.Fd())
	if err := syscall.SetHandleInformation(h, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT); err != nil {
		t.Fatal(err)
	}
	c, out := self(t, "handle", strconv.FormatUint(uint64(h), 10))
	if err := Run(context.Background(), c, 0); err != nil || out.String() != "false" {
		t.Errorf("the program got the handle: %q %v", out, err)
	}
	// The same handle, listed: the check can tell.
	c, out = self(t, "handle", strconv.FormatUint(uint64(h), 10))
	c.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{h}}
	if err := Run(context.Background(), c, 0); err != nil || out.String() != "true" {
		t.Errorf("a listed handle: %q %v", out, err)
	}
}

func TestEnv(t *testing.T) {
	got := Env([]string{"Path=C:\\x", "git_dir=C:\\y", "GIT_CONFIG_PARAMETERS='a'", "GCM_INTERACTIVE=1", "Ssh_AskPass=x",
		"HOME=C:\\h", "SystemRoot=C:\\Windows", "GITBOX=1", "ENVIRONMENT=1", "HOMEPATH=x", "=C:=C:\\"}, "HOME=C:\\ours", "GIT_DIR=C:\\ours")
	want := []string{"Path=C:\\x", "SystemRoot=C:\\Windows", "GITBOX=1", "ENVIRONMENT=1", "=C:=C:\\", "HOME=C:\\ours", "GIT_DIR=C:\\ours"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

package courier

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

// The test program is the courier too, with questions of its own.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case Command:
			extra = map[string]func(*server, *question) (*answer, error){"hold": hold, "try": try}
			os.Exit(Main())
		case "attack":
			attackMain(os.Args[2], os.Args[3])
			os.Exit(0)
		case "parent":
			parentMain()
		case "gitbox":
			m := []byte(marker())
			fmt.Println(winsys.CloseThisProcess(), os.Getpid(), uintptr(unsafe.Pointer(&m[0])))
			io.Copy(io.Discard, os.Stdin)
			os.Exit(len(m) - len(marker()))
		}
	}
	os.Exit(m.Run())
}

// marker is what the attacks look for. It is put together at run time, so
// that no program's file holds it.
func marker() string { return strings.Join([]string{"ghu", "MARKER", "0123456789", "abcdef"}, "_") }

// hold has the courier hold a sign-in, and says where in memory it is.
func hold(s *server, q *question) (*answer, error) {
	// Threads that come from checking a certificate must be closed too.
	if err := verify(tls.ConnectionState{ServerName: "github.com", PeerCertificates: []*x509.Certificate{selfSigned()}}); err == nil {
		return nil, errors.New("took a certificate that nobody signed")
	}
	sec, err := auth.NewSecret([]byte(marker()))
	if err != nil {
		return nil, err
	}
	s.tok, s.git.Token = &auth.Token{Secret: sec, Kind: auth.KindApp}, sec
	var at uintptr
	sec.Use(func(b []byte) error { at = uintptr(unsafe.Pointer(&b[0])); return nil })
	return nil, &Problem{"held", fmt.Sprintf("%d %v", at, sec.Locked())}
}

// selfSigned is a certificate for github.com that nobody vouches for.
func selfSigned() *x509.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"github.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	if c, err = x509.ParseCertificate(der); err != nil {
		panic(err)
	}
	return c
}

// try is what the courier itself cannot do.
func try(_ *server, q *question) (*answer, error) {
	var can []string
	profile := filepath.Join(filepath.Dir(filepath.Dir(os.Getenv("LOCALAPPDATA"))), "gbcourier.txt")
	if _, err := os.ReadFile(profile); err == nil {
		can = append(can, "read a file of the user's")
	}
	if err := os.WriteFile(profile+".new", nil, 0o600); err == nil {
		can = append(can, "write into the user's folder")
	}
	if err := exec.Command(filepath.Join(winsys.SystemDirectory(), "whoami.exe")).Run(); err == nil {
		can = append(can, "start a program")
	}
	if c, err := net.DialTimeout("tcp", q.Git.Service, 2*time.Second); err == nil {
		c.Close()
		can = append(can, "reach a server on this PC")
	}
	for _, kv := range os.Environ() {
		if n, _, _ := strings.Cut(kv, "="); n != "" && n != "SystemRoot" && n != "LOCALAPPDATA" && n != "TEMP" && n != "TMP" {
			can = append(can, "see the variable "+n)
		}
	}
	return nil, &Problem{"tried", strings.Join(can, ", ")}
}

func startHere(t *testing.T) *Process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Start(exe, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := p.Open(t.Context(), Settings{Owner: "octo", Repo: "web"}); err != nil {
		t.Fatal(err)
	}
	return p
}

// own asks one of the test's questions.
func own(t *testing.T, p *Process, op string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = p.ask(t.Context(), ask{Op: op, Git: &GitRequest{Service: l.Addr().String()}}, nil, nil, nil)
	var pr *Problem
	if !errors.As(err, &pr) || pr.Kind == "" {
		t.Fatalf("%s: %v", op, err)
	}
	return pr.Text
}

// The very first start registers the container, also when several start at
// once.
func TestCourierFirstStarts(t *testing.T) {
	defer func(f func() (string, error)) { containerName = f }(containerName)
	me, err := winsys.UserSID()
	if err != nil {
		t.Fatal(err)
	}
	container := "Gitbox1." + me
	containerName = func() (string, error) { return container, nil }
	exe, _ := os.Executable()
	for range 3 {
		winsys.DeleteContainer(container)
		var all sync.WaitGroup
		for range 4 {
			all.Add(1)
			go func() {
				defer all.Done()
				p, err := Start(exe, t.TempDir())
				if err != nil {
					t.Error(err)
					return
				}
				defer p.Close()
				if err := p.Open(t.Context(), Settings{Owner: "octo", Repo: "web"}); err != nil {
					t.Error(err)
				}
			}()
		}
		all.Wait()
	}
	if err := winsys.DeleteContainer(container); err != nil {
		t.Error(err)
	}
}

func TestCourierIsConfined(t *testing.T) {
	home, _ := os.UserHomeDir()
	f := filepath.Join(home, "gbcourier.txt")
	if err := os.WriteFile(f, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f)
	p := startHere(t)
	if can := own(t, p, "try"); can != "" {
		t.Errorf("the courier can %s", can)
	}
}

// The way to GitHub is the one that is open. It needs the internet.
func TestCourierReachesGitHub(t *testing.T) {
	if os.Getenv("GITBOX_TEST_INTERNET") == "" {
		t.Skip("GITBOX_TEST_INTERNET is not set")
	}
	exe, _ := os.Executable()
	p, err := Start(exe, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Open(t.Context(), Settings{Owner: "git", Repo: "git"}); err != nil {
		t.Fatal(err)
	}
	var refs bytes.Buffer
	if err := p.Git(t.Context(), GitRequest{Service: "git-upload-pack", Refs: true, Protocol: "version=2"}, nil, &refs); err != nil || !strings.Contains(refs.String(), "version 2") {
		t.Errorf("%q %v", &refs, err)
	}
}

// The courier ends when its pipe does: after Close, and when Gitbox is
// ended without a word.
func TestCourierEnds(t *testing.T) {
	p := startHere(t)
	own(t, p, "hold")
	start := time.Now()
	if err := p.Close(); err != nil || time.Since(start) > 3*time.Second {
		t.Errorf("closed after %v: %v", time.Since(start), err)
	}
	if err := p.Close(); err != nil {
		t.Errorf("closed again: %v", err)
	}
	if _, err := p.Revoke(t.Context()); !errors.Is(err, ErrGone) {
		t.Errorf("after the end: %v", err)
	}

	exe, _ := os.Executable()
	c := exec.Command(exe, "parent")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var pid uint32
	if _, err := fmt.Fscan(out, &pid); err != nil {
		t.Fatal(err)
	}
	h, err := syscall.OpenProcess(winsys.Synchronize, false, pid)
	if err != nil {
		t.Fatalf("waiting for courier %d: %v", pid, err)
	}
	defer syscall.CloseHandle(h)
	c.Process.Kill()
	c.Wait()
	if s, err := syscall.WaitForSingleObject(h, 5000); err != nil || s != syscall.WAIT_OBJECT_0 {
		t.Errorf("the courier outlived Gitbox: %v %v", s, err)
	}
}

func parentMain() {
	exe, _ := os.Executable()
	p, err := Start(exe, os.TempDir())
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println(p.PID)
	time.Sleep(time.Minute)
}

// Every way that another program of the same user has into a process is
// closed (WINDOWS.md, E4). The same attack on an ordinary process shows
// that it is one.
func TestNoWayIntoTheCourier(t *testing.T) {
	p := startHere(t)
	at := strings.Fields(own(t, p, "hold"))
	got := attack(t, p.PID, at[0])
	if len(got) < 25 {
		t.Errorf("only %d ways tried", len(got))
	}
	for how, r := range got {
		if r != "refused" {
			t.Errorf("%s: %s", how, r)
		}
	}
	// It still holds the sign-in and answers.
	if r := own(t, p, "try"); r != "" {
		t.Error(r)
	}

	// The same on this process, which protects nothing.
	m := []byte(marker())
	got = attack(t, uint32(os.Getpid()), fmt.Sprint(uintptr(unsafe.Pointer(&m[0]))))
	for _, how := range []string{"process VM_READ", "process DUP_HANDLE", "read the token from memory", "thread SET_CONTEXT", "token DUPLICATE", "memory dump", "rewrite the rights, then read"} {
		if !strings.HasPrefix(got[how], "ALLOWED") {
			t.Errorf("on an ordinary process, %s: %s: this attack proves nothing", how, got[how])
		}
	}
	if !bytes.Equal(m, []byte(marker())) {
		t.Error("the attack changed memory")
	}
}

// attack has another program attack the process pid.
func attack(t *testing.T, pid uint32, at string) map[string]string {
	t.Helper()
	exe, _ := os.Executable()
	out, err := exec.Command(exe, "attack", fmt.Sprint(pid), at).Output()
	r := map[string]string{}
	if err != nil || json.Unmarshal(out, &r) != nil {
		t.Fatalf("attack: %v %q", err, out)
	}
	return r
}

// Gitbox itself closes what it can after it has started.
func TestGitboxIsClosed(t *testing.T) {
	exe, _ := os.Executable()
	c := exec.Command(exe, "gitbox")
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Wait()
	defer in.Close()
	var said, at string
	var pid uint32
	if _, err := fmt.Fscan(out, &said, &pid, &at); err != nil || said != "<nil>" {
		t.Fatalf("%s %v", said, err)
	}
	got := attack(t, pid, at)
	for _, how := range []string{"process VM_READ", "process VM_WRITE", "process DUP_HANDLE", "process CREATE_THREAD", "process QUERY_INFORMATION", "process WRITE_DAC",
		"process WRITE_OWNER", "read the token from memory", "rewrite the rights, then read", "memory dump", "debugger"} {
		if got[how] != "refused" {
			t.Errorf("%s: %s", how, got[how])
		}
	}
	if got["process TERMINATE"] != "ALLOWED" {
		t.Errorf("the user cannot end it: %s", got["process TERMINATE"])
	}
}

var (
	kernel32  = syscall.NewLazyDLL("kernel32.dll")
	advapi32  = syscall.NewLazyDLL("advapi32.dll")
	dbghelp   = syscall.NewLazyDLL(winsys.SystemDirectory() + `\dbghelp.dll`)
	readMem   = kernel32.NewProc("ReadProcessMemory")
	openThr   = kernel32.NewProc("OpenThread")
	firstThr  = kernel32.NewProc("Thread32First")
	nextThr   = kernel32.NewProc("Thread32Next")
	debugIt   = kernel32.NewProc("DebugActiveProcess")
	debugEnd  = kernel32.NewProc("DebugActiveProcessStop")
	debugKeep = kernel32.NewProc("DebugSetProcessKillOnExit")
	setRights = advapi32.NewProc("SetKernelObjectSecurity")
	writeDump = dbghelp.NewProc("MiniDumpWriteDump")
)

func word(err error) string {
	switch {
	case err == nil:
		return "ALLOWED"
	case errors.Is(err, syscall.ERROR_ACCESS_DENIED):
		return "refused"
	}
	return "error: " + err.Error()
}

// attackMain tries everything a program of the same user could do to the
// process pid, which keeps marker at address at, and prints what came of
// each.
func attackMain(pidArg, at string) {
	var pid uint32
	var addr uintptr
	fmt.Sscan(pidArg, &pid)
	fmt.Sscan(at, &addr)
	r := map[string]string{}
	// An administrator's program may debug everything if it says so, and
	// SSH says so for it. Another one meets the access list.
	for _, n := range []string{"SeDebugPrivilege", "SeTakeOwnershipPrivilege", "SeBackupPrivilege", "SeRestorePrivilege"} {
		if err := winsys.DropPrivilege(n); err != nil {
			r["dropping "+n] = err.Error()
		}
	}
	open := func(access uint32) (syscall.Handle, error) { return syscall.OpenProcess(access, false, pid) }
	const (
		vmRead, vmWrite, dupHandle, createThread = 0x10, 0x28, 0x40, 0x2
		queryInfo, setInfo, suspend, terminate   = 0x400, 0x200, 0x800, 0x1
	)
	for n, a := range map[string]uint32{"VM_READ": vmRead, "VM_WRITE": vmWrite, "DUP_HANDLE": dupHandle, "CREATE_THREAD": createThread,
		"QUERY_INFORMATION": queryInfo, "QUERY_LIMITED": winsys.ProcessQueryLimitedInformation, "SET_INFORMATION": setInfo, "SUSPEND_RESUME": suspend,
		"TERMINATE": terminate, "READ_CONTROL": winsys.ReadControl, "WRITE_DAC": winsys.WriteDAC, "WRITE_OWNER": winsys.WriteOwner} {
		h, err := open(a)
		r["process "+n] = word(err)
		if err == nil {
			syscall.CloseHandle(h)
		}
	}
	read := func() string {
		h, err := open(vmRead)
		if err != nil {
			return word(err)
		}
		defer syscall.CloseHandle(h)
		b := make([]byte, len(marker()))
		var n uintptr
		if ok, _, e := readMem.Call(uintptr(h), addr, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n))); ok == 0 {
			return word(e)
		}
		if string(b) != marker() {
			return "read something else"
		}
		return "ALLOWED"
	}
	r["read the token from memory"] = read()

	r["rewrite the rights, then read"] = "refused"
	if h, err := open(winsys.WriteDAC); err == nil {
		if sa, free, err := winsys.Attributes("D:(A;;GA;;;WD)"); err == nil {
			const dacl = 4
			if ok, _, _ := setRights.Call(uintptr(h), dacl, sa.SecurityDescriptor); ok != 0 {
				r["rewrite the rights, then read"] = read()
			}
			free()
		}
		syscall.CloseHandle(h)
	}

	var threads []uintptr
	if snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPTHREAD, 0); err == nil {
		var e struct {
			Size, Usage, ID, Process uint32
			_                        [3]uint32
		}
		e.Size = uint32(unsafe.Sizeof(e))
		for ok, _, _ := firstThr.Call(uintptr(snap), uintptr(unsafe.Pointer(&e))); ok != 0; ok, _, _ = nextThr.Call(uintptr(snap), uintptr(unsafe.Pointer(&e))) {
			if e.Process == pid {
				threads = append(threads, uintptr(e.ID))
			}
		}
		syscall.CloseHandle(snap)
	}
	for n, a := range map[string]uintptr{"SET_CONTEXT": 0x10, "GET_CONTEXT": 0x8, "SUSPEND_RESUME": 0x2, "WRITE_DAC": winsys.WriteDAC, "IMPERSONATE": 0x100} {
		opened := 0
		for _, id := range threads {
			if h, _, _ := openThr.Call(a, 0, id); h != 0 {
				opened++
				syscall.CloseHandle(syscall.Handle(h))
			}
		}
		switch {
		case len(threads) < 2:
			r["thread "+n] = fmt.Sprintf("saw %d threads", len(threads))
		case opened > 0:
			r["thread "+n] = fmt.Sprintf("ALLOWED for %d of %d", opened, len(threads))
		default:
			r["thread "+n] = "refused"
		}
	}

	for n, a := range map[string]uint32{"QUERY": syscall.TOKEN_QUERY, "DUPLICATE": syscall.TOKEN_DUPLICATE, "ADJUST_DEFAULT": syscall.TOKEN_ADJUST_DEFAULT, "WRITE_DAC": winsys.WriteDAC} {
		r["token "+n] = "refused"
		if h, err := open(winsys.ProcessQueryLimitedInformation); err == nil {
			var tok syscall.Token
			err = syscall.OpenProcessToken(h, a, &tok)
			r["token "+n] = word(err)
			if err == nil {
				tok.Close()
			}
			syscall.CloseHandle(h)
		}
	}

	r["memory dump"] = "refused"
	if h, err := open(queryInfo | vmRead | dupHandle); err == nil {
		name := filepath.Join(os.TempDir(), fmt.Sprintf("gbdump-%d.dmp", pid))
		if f, err := os.Create(name); err == nil {
			ok, _, e := writeDump.Call(uintptr(h), uintptr(pid), f.Fd(), 0, 0, 0, 0) // a small one will do
			f.Close()
			os.Remove(name)
			if ok != 0 {
				e = nil
			}
			r["memory dump"] = word(e)
		}
		syscall.CloseHandle(h)
	}

	debugKeep.Call(0)
	r["debugger"] = "refused"
	if ok, _, e := debugIt.Call(uintptr(pid)); ok != 0 {
		debugKeep.Call(0)
		debugEnd.Call(uintptr(pid))
		r["debugger"] = "ALLOWED"
	} else if !errors.Is(e, syscall.ERROR_ACCESS_DENIED) {
		r["debugger"] = "error: " + e.Error()
	}
	json.NewEncoder(os.Stdout).Encode(r)
}

// Gitbox may lie in the user's own folder, which an AppContainer cannot
// read, and in one where the user may change nothing.
func TestCourierFromAnyFolder(t *testing.T) {
	self, _ := os.Executable()
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	dir, err := os.MkdirTemp(home, "gbcourier")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	exe, private := filepath.Join(dir, "gitbox.exe"), filepath.Join(dir, "private")
	if err := os.WriteFile(exe, b, 0o600); err != nil {
		t.Fatal(err)
	}
	start := func() []string {
		t.Helper()
		p, err := Start(exe, private)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Open(t.Context(), Settings{Owner: "octo", Repo: "web"}); err != nil {
			t.Error(err)
		}
		if err := p.Close(); err != nil {
			t.Error(err)
		}
		copies, _ := filepath.Glob(filepath.Join(private, "*"))
		return copies
	}
	if c := start(); len(c) != 0 {
		t.Errorf("copied without need: %v", c)
	}
	// Another one, which everyone may read and run, and whose rights
	// nobody may change: the entry for the owner takes that from it too.
	exe = filepath.Join(dir, "other.exe")
	if err := os.WriteFile(exe, b, 0o600); err != nil {
		t.Fatal(err)
	}
	icacls := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(filepath.Join(winsys.SystemDirectory(), "icacls.exe"), append([]string{exe}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v %s", err, out)
		}
	}
	// Some PCs give a new file entries of its own, which are not inherited:
	// with one for the administrators, an administrator may change it.
	icacls("/reset")
	icacls("/inheritance:r", "/grant", "*S-1-1-0:(RX,D)", "/grant", "*S-1-3-4:(RX,D)")
	first := start()
	if len(first) != 1 {
		rights, _ := exec.Command(filepath.Join(winsys.SystemDirectory(), "icacls.exe"), exe).CombinedOutput()
		t.Fatalf("copies: %v, with %s", first, rights)
	}
	if again := start(); len(again) != 1 || again[0] != first[0] {
		t.Errorf("then: %v", again)
	}
	os.WriteFile(first[0], []byte("not the program"), 0o600)
	start()
}

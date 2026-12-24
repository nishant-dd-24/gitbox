package courier

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/winsys"
)

const (
	// Command is how gitbox.exe is started as the courier.
	Command = "__courier"
	// memoryLimit is several times what the courier needs.
	memoryLimit = 512 << 20
	// endLimit is how long the courier may take to erase the credential
	// and end, before Windows ends it.
	endLimit = 5 * time.Second
	ended    = 0x67627832 // exit status of a courier that was ended so
)

// containerName is the AppContainer's name, registered once for each
// Windows account that uses Gitbox. It holds the account: two in the same
// Windows session cannot use one container at the same time (F-W34).
var containerName = func() (string, error) {
	me, err := winsys.UserSID()
	return "Gitbox." + me, err
}

// Process is a running courier.
type Process struct {
	*Client
	PID uint32
	// Gone is closed when the courier has ended, however it did.
	Gone <-chan struct{}
}

// Start starts a courier from the program exe: gitbox.exe itself. It is
// confined and closed to other programs from its first instruction
// (WINDOWS.md §6.1), and ends with this process. private is a folder of
// Gitbox's own, for a copy of the program where the confined one may not
// read exe.
func Start(exe, private string) (_ *Process, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("starting the part of Gitbox that holds the GitHub sign-in: %w", err)
		}
	}()
	name, err := containerName()
	if err != nil {
		return nil, err
	}
	box, err := winsys.OpenContainer(name, "Holds the GitHub sign-in of a Gitbox session")
	if err != nil {
		return nil, fmt.Errorf("container: %w", err)
	}
	defer box.Close()
	if exe, err = readable(box, exe, private); err != nil {
		return nil, err
	}
	token, err := winsys.OwnToken(winsys.OwnerOnly)
	if err != nil {
		return nil, err
	}
	defer token.Close()
	job, err := winsys.CreateJob(winsys.JobActiveProcesses|winsys.JobMemory|winsys.JobNoErrorDialogs|winsys.JobKillOnClose, 1, memoryLimit)
	if err != nil {
		return nil, fmt.Errorf("job: %w", err)
	}
	defer func() {
		if err != nil {
			syscall.CloseHandle(job)
		}
	}()
	to, stdin, err := winsys.Pipe(true)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(stdin)
	from, stdout, err := winsys.Pipe(false)
	if err != nil {
		to.Close()
		return nil, err
	}
	defer syscall.CloseHandle(stdout)
	process, pid, err := winsys.Spawn(&winsys.Program{Path: exe, Args: []string{Command}, Dir: winsys.SystemDirectory(), Env: environment(),
		Stdin: stdin, Stdout: stdout, Token: token, Container: box, Capabilities: []string{winsys.InternetClient},
		Job: job, Rights: winsys.NoRights, LaterRights: winsys.NoRights, TokenRights: winsys.CopyToken, NoConsole: true})
	if err == nil {
		// Nobody can take the full handle over from this process.
		process, err = winsys.Limited(process)
	}
	if err != nil {
		to.Close()
		from.Close()
		return nil, err
	}

	gone := make(chan struct{})
	go func() {
		syscall.WaitForSingleObject(process, syscall.INFINITE)
		close(gone)
	}()
	var once sync.Once
	end := func() error {
		once.Do(func() {
			// Closing waits for a write that hangs.
			go to.Close()
			select {
			case <-gone:
			case <-time.After(endLimit):
				err = errors.New("the courier did not end by itself and was stopped")
				winsys.EndJob(job, ended)
				<-gone
			}
			syscall.CloseHandle(job)
			syscall.CloseHandle(process)
			from.Close()
		})
		return err
	}
	return &Process{Client: NewClient(from, to, end), PID: pid, Gone: gone}, nil
}

// readable returns exe if a program in box can be started from it. It
// can from "Program Files", but not from a folder of the user's: there box
// is given the right to read this one file. Where that is not possible, as
// on a network drive or in a folder of the administrator's, it is a copy
// in private.
func readable(box *winsys.Container, exe, private string) (string, error) {
	where, err := winsys.FinalPath(exe)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(where, `UNC\`) {
		if ok, err := box.CanRun(exe); err == nil && ok || box.LetRun(exe) == nil {
			return exe, nil
		}
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	copied := filepath.Join(private, fmt.Sprintf("courier-%x.exe", sha256.Sum256(b)))
	if have, err := os.ReadFile(copied); err != nil || !bytes.Equal(have, b) {
		old, _ := filepath.Glob(filepath.Join(private, "courier-*"))
		for _, name := range old {
			os.Remove(name) // one that runs stays
		}
		if err := writeCopy(private, copied, b); err != nil {
			return "", fmt.Errorf("a copy of the program for it: %w", err)
		}
	}
	if ok, err := box.CanRun(copied); err != nil || !ok {
		if err := box.LetRun(copied); err != nil {
			return "", fmt.Errorf("a copy of the program for it: %w", err)
		}
	}
	return copied, nil
}

func writeCopy(dir, name string, b []byte) error {
	if err := fsafe.MkdirAll(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "courier-*.new")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = fsafe.Replace(f.Name(), name)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// environment is all that the courier gets: without these two a program in
// an AppContainer does not start.
func environment() []string {
	var env []string
	for _, n := range []string{"SystemRoot", "LOCALAPPDATA"} {
		env = append(env, n+"="+os.Getenv(n))
	}
	return env
}

// transport is the way to GitHub from inside. Windows checks the server's
// certificate, and creates things for that which it must be able to open
// again: they get another access list than the courier's threads (F-W35).
func transport(proxy string) (http.RoundTripper, error) {
	tr, err := auth.NewTransport(proxy)
	if err != nil {
		return nil, err
	}
	tr.TLSClientConfig = &tls.Config{
		// Go would check it on any thread. verify does the same check.
		InsecureSkipVerify: true,
		VerifyConnection:   verify,
	}
	return tr, nil
}

func verify(c tls.ConnectionState) error {
	if len(c.PeerCertificates) == 0 || c.ServerName == "" {
		return errors.New("the server showed no certificate")
	}
	o := x509.VerifyOptions{DNSName: c.ServerName, Intermediates: x509.NewCertPool()}
	for _, more := range c.PeerCertificates[1:] {
		o.Intermediates.AddCert(more)
	}
	return winsys.WithLaterRights(winsys.OwnerOnly, func() error {
		_, err := c.PeerCertificates[0].Verify(o)
		return err
	})
}

// Main is `gitbox __courier`.
func Main() int {
	github.Transport = transport
	// What goes wrong is said on the pipe or not at all: a report of the
	// runtime's would show what lies in memory.
	debug.SetTraceback("none")
	if err := Serve(os.Stdin, os.Stdout); err != nil {
		return 1
	}
	return 0
}

package shim

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseForward(t *testing.T) {
	good := map[string]string{
		"127.0.0.1:3128=/run/gitbox/egress.sock": "127.0.0.1:3128=/run/gitbox/egress.sock",
		"[::1]:3129=/run/gitbox/git.sock":        "[::1]:3129=/run/gitbox/git.sock",
	}
	for in, want := range good {
		f, err := ParseForward(in)
		if err != nil || f.String() != want {
			t.Errorf("%s: %v %v", in, f, err)
		}
	}
	for _, bad := range []string{
		"127.0.0.1:3128", "0.0.0.0:3128=/s", "10.0.0.1:1=/s", "127.0.0.1:0=/s",
		"localhost:3128=/s", "127.0.0.1:3128=rel.sock", "127.0.0.1:3128=/a/../b",
	} {
		if _, err := ParseForward(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestServeForwards(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "svc.sock")
	ul, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ul.Close()
	go func() {
		for {
			c, err := ul.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	// Find a free loopback port.
	tl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := tl.Addr().String()
	tl.Close()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go Serve([]Forward{{Listen: addr, Target: sock}}, w)
	r.SetReadDeadline(time.Now().Add(5 * time.Second))
	var b [1]byte
	if n, _ := r.Read(b[:]); n != 1 || b[0] != Ready {
		t.Fatal("no ready byte")
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, "ping\n")
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "ping\n" {
		t.Fatalf("echo %q %v", line, err)
	}
}

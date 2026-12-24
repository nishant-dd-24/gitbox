//go:build !windows

package egress

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestForbidden(t *testing.T) {
	cases := map[string]bool{
		"1.1.1.1":                  false,
		"140.82.112.3":             false,
		"2606:4700::1111":          false,
		"127.0.0.1":                true,
		"10.1.2.3":                 true,
		"172.16.0.1":               true,
		"172.31.255.255":           true,
		"172.32.0.1":               false,
		"192.168.1.1":              true,
		"169.254.169.254":          true,
		"100.64.0.1":               true,
		"0.0.0.0":                  true,
		"224.0.0.1":                true,
		"255.255.255.255":          true,
		"198.18.0.1":               true,
		"::1":                      true,
		"::":                       true,
		"fe80::1":                  true,
		"fd00::1":                  true,
		"ff02::1":                  true,
		"2001:db8::1":              true,
		"::ffff:127.0.0.1":         true,
		"::ffff:1.1.1.1":           false,
		"64:ff9b::7f00:1":          true, // NAT64 of 127.0.0.1
		"64:ff9b::101:101":         false,
		"2002:7f00:1::1":           true,
		"fe80::1%eth0":             true,
		"2001:0:4136:e378::1":      true, // Teredo
		"64:ff9b:1::a00:1":         true,
		"100::1":                   true,
		"2001:4860:4860::8888":     false,
		"::ffff:169.254.169.254":   true,
		"::ffff:10.0.0.1":          true,
		"64:ff9b::a9fe:a9fe":       true,
		"64:ff9b::c0a8:101":        true,
		"192.0.2.10":               true,
		"203.0.113.5":              true,
		"240.0.0.1":                true,
		"8.8.8.8":                  false,
		"2a00:1450:4001:80b::200e": false,
	}
	for s, want := range cases {
		a, err := netip.ParseAddr(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got := Forbidden(a); got != want {
			t.Errorf("Forbidden(%s) = %v, want %v", s, got, want)
		}
	}
	if !Forbidden(netip.Addr{}) {
		t.Error("the zero address must be forbidden")
	}
}

func TestRuleMatch(t *testing.T) {
	rules, err := ParseRules([]string{"github.com", "*.githubusercontent.com:443", "Example.org:8443"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		host string
		port int
		want bool
	}{
		{"github.com", 443, true},
		{"github.com", 80, false},
		{"api.github.com", 443, false},
		{"raw.githubusercontent.com", 443, true},
		{"a.b.githubusercontent.com", 443, true},
		{"githubusercontent.com", 443, false},
		{"evilgithubusercontent.com", 443, false},
		{"example.org", 8443, true},
		{"example.org", 443, false},
	}
	for _, c := range cases {
		got := false
		for _, r := range rules {
			got = got || r.Match(c.host, c.port)
		}
		if got != c.want {
			t.Errorf("%s:%d allowed = %v, want %v", c.host, c.port, got, c.want)
		}
	}
	if _, err := ParseRules([]string{"10.0.0.1"}); err == nil {
		t.Error("an IP literal rule was accepted")
	}
}

// harness runs a proxy with a fake resolver; dials go to a local echo
// server whatever address was vetted, and the dialled address is recorded.
type harness struct {
	t      *testing.T
	p      *Proxy
	addr   string
	echo   net.Listener
	mu     sync.Mutex
	dialed []string
}

func newHarness(t *testing.T, rules []string, dns map[string][]string, configure ...func(*Proxy)) *harness {
	t.Helper()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	rs, err := ParseRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, echo: echo}
	h.p = &Proxy{
		Rules: rs,
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, s := range dns[host] {
				out = append(out, netip.MustParseAddr(s))
			}
			if len(out) == 0 {
				return nil, errors.New("no such host")
			}
			return out, nil
		},
		Dial: func(ctx context.Context, addr string) (net.Conn, error) {
			h.mu.Lock()
			h.dialed = append(h.dialed, addr)
			h.mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, "tcp", echo.Addr().String())
		},
		Local: func() (map[netip.Addr]bool, error) {
			return map[netip.Addr]bool{netip.MustParseAddr("93.184.216.1"): true}, nil
		},
		HeaderTimeout: 2 * time.Second,
	}
	for _, f := range configure {
		f(h.p)
	}
	l, err := net.Listen("unix", t.TempDir()+"/egress.sock")
	if err != nil {
		t.Fatal(err)
	}
	h.addr = l.Addr().String()
	go h.p.Serve(l)
	t.Cleanup(func() { h.p.Close(); echo.Close() })
	return h
}

// request sends raw and returns the status line and the connection.
func (h *harness) request(raw string) (string, net.Conn, *bufio.Reader) {
	h.t.Helper()
	c, err := net.Dial("unix", h.addr)
	if err != nil {
		h.t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, raw); err != nil {
		h.t.Fatal(err)
	}
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil {
		h.t.Fatalf("reading status: %v", err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	return strings.TrimSpace(status), c, br
}

func TestProxyTunnel(t *testing.T) {
	h := newHarness(t, []string{"github.com"}, map[string][]string{"github.com": {"140.82.112.3"}})
	// The first payload bytes ride in the same write as the request.
	status, c, br := h.request("CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\nhello ")
	defer c.Close()
	if status != "HTTP/1.1 200 Connection established" {
		t.Fatalf("status %q", status)
	}
	io.WriteString(c, "world\n")
	line, err := br.ReadString('\n')
	if err != nil || line != "hello world\n" {
		t.Fatalf("echo %q, %v", line, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.dialed) != 1 || h.dialed[0] != "140.82.112.3:443" {
		t.Fatalf("dialed %v; the proxy must dial the vetted address, not the name", h.dialed)
	}
}

func TestProxyRefusals(t *testing.T) {
	h := newHarness(t, []string{"github.com", "*.example.com", "mixed.example.org", "local.example.org", "six.example.org"},
		map[string][]string{
			"github.com":        {"140.82.112.3"},
			"a.example.com":     {"127.0.0.1"},
			"b.example.com":     {"169.254.169.254"},
			"mixed.example.org": {"1.1.1.1", "10.0.0.1"},
			"local.example.org": {"93.184.216.1"},
			"six.example.org":   {"::ffff:192.168.0.1"},
		})
	cases := []struct{ raw, want string }{
		{"GET http://github.com/ HTTP/1.1\r\nHost: github.com\r\n\r\n", "405"},
		{"CONNECT 140.82.112.3:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT [::1]:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT github.com:22 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT gitlab.com:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT a.example.com:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT b.example.com:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT mixed.example.org:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT local.example.org:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT six.example.org:443 HTTP/1.1\r\n\r\n", "403"},
		{"CONNECT nx.example.com:443 HTTP/1.1\r\n\r\n", "502"},
		{"CONNECT github.com HTTP/1.1\r\n\r\n", "400"},
		{"CONNECT github.com:0 HTTP/1.1\r\n\r\n", "400"},
		{"CONNECT github.com:443\r\n\r\n", "400"},
		{"CONNECT gith%ub.com:443 HTTP/1.1\r\n\r\n", "400"},
		{"CONNECT [fe80::1%25eth0]:443 HTTP/1.1\r\n\r\n", "403"},
		{"\r\n", "400"},
		{"CONNECT github.com:443 HTTP/1.1\r\nX: " + strings.Repeat("a", 9000) + "\r\n\r\n", "431"},
		{oneLine(maxHeaderBytes + 1), "431"},
	}
	for _, c := range cases {
		status, conn, _ := h.request(c.raw)
		conn.Close()
		if !strings.HasPrefix(status, "HTTP/1.1 "+c.want+" ") {
			t.Errorf("%q: status %q, want %s", c.raw[:min(len(c.raw), 50)], status, c.want)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.dialed) != 0 {
		t.Fatalf("refused requests dialled %v", h.dialed)
	}
}

// oneLine is a whole request of n bytes, nearly all of it one header line.
func oneLine(n int) string {
	head, tail := "CONNECT github.com:443 HTTP/1.1\r\nX: ", "\r\n\r\n"
	return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
}

// The documented limit is 8 KiB for the whole request, also when nearly
// all of it is one line.
func TestProxyLongHeaderLine(t *testing.T) {
	for _, n := range []int{4096 + 60, maxHeaderBytes} {
		host, port, err := readConnect(bufio.NewReaderSize(strings.NewReader(oneLine(n)), maxHeaderBytes))
		if err != nil || host != "github.com" || port != 443 {
			t.Errorf("%d bytes: %q %d %v", n, host, port, err)
		}
	}
	h := newHarness(t, []string{"github.com:443"}, map[string][]string{"github.com": {"140.82.112.3"}})
	status, c, _ := h.request(oneLine(6000))
	defer c.Close()
	if !strings.Contains(status, "200") {
		t.Errorf("a 6000 byte header line: %q", status)
	}
}

// Connections that never finish their request do not take the places of
// the tunnels, and do not keep others out.
func TestProxySlowRequestsKeepNobodyOut(t *testing.T) {
	h := newHarness(t, []string{"github.com:443"}, map[string][]string{"github.com": {"140.82.112.3"}}, func(p *Proxy) {
		p.MaxConns, p.HeaderTimeout = 4, time.Minute
	})
	var slow []net.Conn
	for i := 0; i < 8; i++ {
		c, err := net.Dial("unix", h.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		io.WriteString(c, "CONNECT github.com:443 HTTP/1.1\r\nX: ")
		slow = append(slow, c)
	}
	for i := 0; i < 4; i++ { // every tunnel is still free
		status, c, _ := h.request("CONNECT github.com:443 HTTP/1.1\r\n\r\n")
		defer c.Close()
		if !strings.Contains(status, "200") {
			t.Fatalf("request %d beside slow ones: %q", i, status)
		}
	}
	status, c, _ := h.request("CONNECT github.com:443 HTTP/1.1\r\n\r\n")
	defer c.Close()
	if !strings.Contains(status, "503") {
		t.Errorf("a tunnel past the limit: %q", status)
	}
	// The oldest slow one was ended, and told why.
	slow[0].SetReadDeadline(time.Now().Add(5 * time.Second))
	b, _ := io.ReadAll(slow[0])
	if !strings.Contains(string(b), "503") || !strings.Contains(string(b), "still sending their request") {
		t.Errorf("the oldest slow connection got %q", b)
	}
}

// TestProxyLocalAddressesChange: an address the host takes during the
// session is refused from then on, and no connection is made while the
// host's addresses cannot be read.
func TestProxyLocalAddressesChange(t *testing.T) {
	var mu sync.Mutex
	local, lerr := map[netip.Addr]bool{}, error(nil)
	h := newHarness(t, []string{"vpn.example.org"}, map[string][]string{"vpn.example.org": {"93.184.216.7"}}, func(p *Proxy) {
		p.Local = func() (map[netip.Addr]bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return local, lerr
		}
	})
	for _, c := range []struct {
		name, want string
		change     func()
	}{
		{"another host's address", "200", func() {}},
		{"now the host's own", "403", func() { local = map[netip.Addr]bool{netip.MustParseAddr("93.184.216.7"): true} }},
		{"unreadable", "502", func() { local, lerr = nil, errors.New("no netlink") }},
		{"another host's again", "200", func() { lerr = nil }},
	} {
		mu.Lock()
		c.change()
		mu.Unlock()
		status, conn, _ := h.request("CONNECT vpn.example.org:443 HTTP/1.1\r\n\r\n")
		conn.Close()
		if !strings.HasPrefix(status, "HTTP/1.1 "+c.want+" ") {
			t.Errorf("%s: status %q, want %s", c.name, status, c.want)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.dialed) != 2 {
		t.Errorf("dialled %v, want two connections", h.dialed)
	}
}

func TestProxyHeaderTimeout(t *testing.T) {
	h := newHarness(t, []string{"github.com"}, nil, func(p *Proxy) { p.HeaderTimeout = 200 * time.Millisecond })
	c, err := net.Dial("unix", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "CONNECT github.com:443 HTTP/1.1\r\n")
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	b, _ := io.ReadAll(c)
	if !strings.HasPrefix(string(b), "HTTP/1.1 400 ") {
		t.Fatalf("got %q; a stalled request must be refused and closed", b)
	}
}

func TestProxyCloseEndsTunnels(t *testing.T) {
	h := newHarness(t, []string{"github.com"}, map[string][]string{"github.com": {"140.82.112.3"}})
	status, c, _ := h.request("CONNECT github.com:443 HTTP/1.1\r\n\r\n")
	defer c.Close()
	if !strings.Contains(status, "200") {
		t.Fatalf("status %q", status)
	}
	if err := h.p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.p.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("tunnel still open after Close")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("tunnel still open after Close")
	}
	if _, err := net.Dial("unix", h.addr); err == nil {
		t.Fatal("proxy still accepting after Close")
	}
}

func TestProxyUpstream(t *testing.T) {
	// A fake host proxy that accepts one CONNECT and echoes.
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	got := make(chan string, 1)
	go func() {
		c, err := up.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		line, _ := br.ReadString('\n')
		got <- strings.TrimSpace(line)
		for {
			l, err := br.ReadString('\n')
			if err != nil || l == "\r\n" {
				break
			}
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		io.Copy(c, br)
	}()
	h := newHarness(t, []string{"github.com", "bad.example.com"}, map[string][]string{
		"github.com":      {"140.82.112.3"},
		"bad.example.com": {"10.0.0.1"},
	}, func(p *Proxy) {
		p.Upstream = up.Addr().String()
		p.Dial = func(ctx context.Context, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}
	})
	// A name that resolves to a private address is refused before the
	// upstream proxy is ever contacted.
	if status, c, _ := h.request("CONNECT bad.example.com:443 HTTP/1.1\r\n\r\n"); !strings.Contains(status, " 403 ") {
		t.Fatalf("status %q", status)
	} else {
		c.Close()
	}
	status, c, br := h.request("CONNECT github.com:443 HTTP/1.1\r\n\r\n")
	defer c.Close()
	if !strings.Contains(status, " 200 ") {
		t.Fatalf("status %q", status)
	}
	if line := <-got; line != "CONNECT github.com:443 HTTP/1.1" {
		t.Fatalf("upstream got %q", line)
	}
	io.WriteString(c, "ping\n")
	if line, err := br.ReadString('\n'); err != nil || line != "ping\n" {
		t.Fatalf("echo %q, %v", line, err)
	}
}

// PLAN 7.3: a tunnel that carries nothing either way for IdleTimeout is
// closed; one that keeps moving bytes is not.
func TestProxyIdleTimeout(t *testing.T) {
	h := newHarness(t, []string{"github.com"}, map[string][]string{"github.com": {"140.82.112.3"}},
		func(p *Proxy) { p.IdleTimeout = 300 * time.Millisecond })
	status, c, br := h.request("CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n")
	defer c.Close()
	if status != "HTTP/1.1 200 Connection established" {
		t.Fatalf("status %q", status)
	}
	// Busy for longer than the timeout: still open.
	for i := 0; i < 6; i++ {
		io.WriteString(c, "ping\n")
		if line, err := br.ReadString('\n'); err != nil || line != "ping\n" {
			t.Fatalf("round %d: %q %v", i, line, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Then silent: the proxy closes it.
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := br.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("idle tunnel still open: %v", err)
	}
}

// PLAN 7.3: past the burst, new connections are refused with 429 before
// anything is resolved or dialled.
func TestProxyConnectionRate(t *testing.T) {
	h := newHarness(t, []string{"github.com"}, map[string][]string{"github.com": {"140.82.112.3"}},
		func(p *Proxy) { p.Rate, p.Burst = 0.001, 2 })
	for i := 0; i < 2; i++ {
		status, c, _ := h.request("CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n")
		c.Close()
		if status != "HTTP/1.1 200 Connection established" {
			t.Fatalf("connection %d within the burst: %q", i, status)
		}
	}
	status, c, _ := h.request("CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n")
	c.Close()
	if status != "HTTP/1.1 429 Too Many Requests" {
		t.Fatalf("past the burst: %q", status)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.dialed) != 2 {
		t.Fatalf("dialled %d times, want 2", len(h.dialed))
	}
}

// PLAN 7.4: whatever the sandbox sends, readConnect either refuses it or
// returns a lower-case host name made of name characters and a port that
// was written in plain decimal.
func FuzzReadConnect(f *testing.F) {
	for _, s := range []string{
		"CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n",
		"CONNECT GitHub.COM.:443 HTTP/1.0\r\n\r\n",
		"CONNECT [::1]:443 HTTP/1.1\r\n\r\n",
		"CONNECT 127.0.0.1:443 HTTP/1.1\r\n\r\n",
		"CONNECT a.b:+443 HTTP/1.1\r\n\r\n",
		"CONNECT a.b:0443 HTTP/1.1\r\n\r\n",
		"GET / HTTP/1.1\r\n\r\n",
		"CONNECT a\x00b:443 HTTP/1.1\r\n\r\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		host, port, rerr := readConnect(bufio.NewReaderSize(bytes.NewReader(raw), 4096))
		if rerr != nil {
			if host != "" || port != 0 {
				t.Fatalf("refusal with a target: %q %d", host, port)
			}
			return
		}
		if port < 1 || port > 65535 {
			t.Fatalf("port %d", port)
		}
		if host == "" || host != strings.ToLower(host) || strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789-.") != "" {
			t.Fatalf("host %q", host)
		}
		if _, err := netip.ParseAddr(host); err == nil {
			t.Fatalf("IP address accepted: %q", host)
		}
		first, _, _ := strings.Cut(string(raw), "\n")
		if !strings.Contains(first, ":"+strconv.Itoa(port)+" ") {
			t.Fatalf("port %d not written in plain decimal in %q", port, first)
		}
	})
}

// PLAN 9.2: a handler that panics, or a listener that breaks, is
// reported once to OnFailure; Close is not a failure.
func TestProxyFailureReported(t *testing.T) {
	got := make(chan error, 4)
	h := newHarness(t, []string{"github.com"}, nil, func(p *Proxy) {
		p.Resolve = func(context.Context, string) ([]netip.Addr, error) { panic("resolver blew up") }
		p.OnFailure = func(err error) { got <- err }
	})
	for i := 0; i < 2; i++ {
		c, err := net.Dial("unix", h.addr)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(c, "CONNECT github.com:443 HTTP/1.1\r\n\r\n")
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		io.ReadAll(c)
		c.Close()
	}
	select {
	case err := <-got:
		if !strings.Contains(err.Error(), "internal error: resolver blew up") {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnFailure not called")
	}
	h.p.Close()
	select {
	case err := <-got:
		t.Fatalf("reported twice or on Close: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestProxyListenerFailureReported(t *testing.T) {
	got := make(chan error, 1)
	p := &Proxy{OnFailure: func(err error) { got <- err }}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- p.Serve(l) }()
	time.Sleep(50 * time.Millisecond)
	l.Close()
	if err := <-done; err == nil {
		t.Fatal("Serve returned nil for a broken listener")
	}
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("OnFailure not called")
	}
}

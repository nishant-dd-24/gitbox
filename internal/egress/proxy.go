//go:build !windows

package egress

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/config"
	"github.com/nishant-dd-24/gitbox/internal/logx"
	"github.com/nishant-dd-24/gitbox/internal/ratelimit"
)

// Rule is one allowlist entry: an exact hostname or "*.suffix", and a port.
type Rule struct {
	Host string
	Port int
}

// ParseRules parses config allowlist entries (config.ParseAllow syntax).
func ParseRules(entries []string) ([]Rule, error) {
	var rules []Rule
	for _, e := range entries {
		h, p, err := config.ParseAllow(e)
		if err != nil {
			return nil, fmt.Errorf("allowlist entry %q: %w", e, err)
		}
		rules = append(rules, Rule{Host: h, Port: p})
	}
	return rules, nil
}

// fail reports a failure to OnFailure, once.
func (p *Proxy) fail(err error) {
	p.mu.Lock()
	first := !p.failed
	p.failed = true
	p.mu.Unlock()
	if p.Log != nil {
		p.Log.Errorf("egress proxy failed: %v", err)
	}
	if first && p.OnFailure != nil {
		p.OnFailure(err)
	}
}

// Match reports whether host:port is allowed by the rule. "*.example.com"
// matches any name below example.com but not example.com itself.
func (r Rule) Match(host string, port int) bool {
	if port != r.Port {
		return false
	}
	if suffix, ok := strings.CutPrefix(r.Host, "*"); ok {
		return strings.HasSuffix(host, suffix) && len(host) > len(suffix)
	}
	return host == r.Host
}

// Proxy is the egress CONNECT proxy. Zero values of the optional fields
// select safe defaults.
type Proxy struct {
	Rules []Rule
	// Upstream, if set, is a host:port HTTP proxy that the host itself
	// must use; vetted connections are tunnelled through it (D-029).
	Upstream string
	Log      *logx.Logger

	// Resolve and Dial are replaceable for tests.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, addr string) (net.Conn, error)
	// Local gives the host's own addresses, never dialled; default
	// LocalAddrs. It is asked for every connection, because the host can
	// take a new address (a VPN, another network) during a session. A
	// connection is refused when it fails.
	Local func() (map[netip.Addr]bool, error)

	// OnFailure, if set, is called once if the proxy stops serving other
	// than by Close, or a connection's handler panics (PLAN 9.2). The
	// session ends: a proxy in an unknown state is not used further.
	OnFailure func(error)

	// MaxConns bounds the concurrent tunnels, and apart from them the
	// connections still sending their request; default 64. One more of
	// the latter ends the one that has been sending for the longest, so
	// slow requests never keep others out (they are bounded by Rate, so
	// each still has seconds to finish).
	MaxConns      int
	HeaderTimeout time.Duration // to receive the CONNECT request; default 10 s
	DialTimeout   time.Duration // resolve + connect; default 15 s
	// IdleTimeout closes a tunnel that has carried no bytes either way for
	// this long; default 10 minutes (PLAN 7.3).
	IdleTimeout time.Duration
	// Rate and Burst limit new connections (a second, after a burst), so
	// a loop in the sandbox cannot make the host resolve and dial without
	// end; defaults 20 and 100 (PLAN 7.3).
	Rate  float64
	Burst int

	mu     sync.Mutex
	conns  map[net.Conn]bool
	asking []net.Conn // still sending their request, oldest first
	ln     net.Listener
	done   bool
	failed bool
}

// maxHeaderBytes bounds the whole request, and so also a single line.
const maxHeaderBytes = 8 << 10

// Serve accepts connections on l until Close. It returns nil after Close.
func (p *Proxy) Serve(l net.Listener) error {
	if p.MaxConns <= 0 {
		p.MaxConns = 64
	}
	if p.HeaderTimeout <= 0 {
		p.HeaderTimeout = 10 * time.Second
	}
	if p.DialTimeout <= 0 {
		p.DialTimeout = 15 * time.Second
	}
	if p.IdleTimeout <= 0 {
		p.IdleTimeout = 10 * time.Minute
	}
	if p.Rate <= 0 {
		p.Rate = 20
	}
	if p.Burst < 1 {
		p.Burst = 100
	}
	rate := ratelimit.New(p.Rate, p.Burst)
	if p.Resolve == nil {
		p.Resolve = defaultResolve
	}
	if p.Local == nil {
		p.Local = LocalAddrs
	}
	if p.Dial == nil {
		d := &net.Dialer{}
		p.Dial = func(ctx context.Context, addr string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }
	}
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return l.Close()
	}
	p.ln = l
	p.conns = map[net.Conn]bool{}
	p.mu.Unlock()

	sem := make(chan struct{}, p.MaxConns)
	refusing := make(chan struct{}, refusers)
	for {
		c, err := l.Accept()
		if err != nil {
			p.mu.Lock()
			done := p.done
			p.mu.Unlock()
			if done {
				return nil
			}
			p.fail(fmt.Errorf("accepting connections: %w", err))
			return err
		}
		if !rate.Allow() {
			p.Log.Infof("egress: refused connection: more than %d new connections in a short time", p.Burst)
			refuseConn(c, 429, "too many new connections in a short time", refusing)
			continue
		}
		if !p.track(c) {
			c.Close()
			continue
		}
		c.SetReadDeadline(time.Now().Add(p.HeaderTimeout))
		p.startAsking(c)
		go func() {
			defer func() { p.untrack(c); c.Close() }()
			defer func() {
				if r := recover(); r != nil {
					p.fail(fmt.Errorf("internal error: %v", r))
				}
			}()
			p.handle(c, sem)
		}()
	}
}

// Close stops accepting and tears down every open tunnel. After Close
// returns, no connection made through the proxy remains open. Calling it
// again does nothing.
func (p *Proxy) Close() error {
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return nil
	}
	p.done = true
	ln := p.ln
	conns := p.conns
	p.conns = nil
	p.mu.Unlock()
	var err error
	if ln != nil {
		err = ln.Close()
	}
	for c := range conns {
		c.Close()
	}
	return err
}

func (p *Proxy) track(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return false
	}
	p.conns[c] = true
	return true
}

func (p *Proxy) untrack(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conns != nil {
		delete(p.conns, c)
	}
}

// startAsking records c as still sending its request. Past MaxConns the
// oldest such connection is ended: its read fails at once.
func (p *Proxy) startAsking(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asking = append(p.asking, c)
	if len(p.asking) > p.MaxConns {
		old := p.asking[0]
		p.asking = append([]net.Conn(nil), p.asking[1:]...)
		old.SetReadDeadline(time.Unix(1, 0))
	}
}

// doneAsking reports whether c was still waited for, and not ended by
// startAsking.
func (p *Proxy) doneAsking(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, x := range p.asking {
		if x == c {
			p.asking = append(p.asking[:i:i], p.asking[i+1:]...)
			return true
		}
	}
	return false
}

// Refusal is why a request was refused.
type Refusal struct {
	Status int
	Reason string
}

func (r *Refusal) Error() string { return r.Reason }

func refuse(status int, format string, args ...any) *Refusal {
	return &Refusal{Status: status, Reason: fmt.Sprintf(format, args...)}
}

// handle serves one connection, whose read deadline is already set. The
// tunnel takes a place in sem only once the request has arrived.
func (p *Proxy) handle(c net.Conn, sem chan struct{}) {
	br := bufio.NewReaderSize(c, maxHeaderBytes)
	host, port, rerr := readConnect(br)
	if waited := p.doneAsking(c); rerr != nil && !waited {
		rerr = refuse(503, "too many connections are still sending their request")
	}
	if rerr == nil {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		default:
			rerr = refuse(503, "too many connections")
		}
	}
	if rerr != nil {
		p.Log.Infof("egress: refused: %s", rerr.Reason)
		reply(c, rerr.Status, rerr.Reason)
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(context.Background(), p.DialTimeout)
	up, rerr := p.connect(ctx, host, port)
	cancel()
	if rerr != nil {
		p.Log.Infof("egress: refused %s: %s", target, rerr.Reason)
		reply(c, rerr.Status, rerr.Reason)
		return
	}
	if !p.track(up) {
		up.Close()
		return
	}
	defer func() { p.untrack(up); up.Close() }()
	c.SetReadDeadline(time.Time{})
	if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	p.Log.Infof("egress: tunnel to %s", target)
	// Bytes the client sent after the request (e.g. a TLS ClientHello)
	// are already buffered.
	if n := br.Buffered(); n > 0 {
		b, _ := br.Peek(n)
		if _, err := up.Write(b); err != nil {
			return
		}
	}
	splice(c, up, p.IdleTimeout)
	p.Log.Debugf("egress: tunnel to %s closed", target)
}

// readConnect parses an HTTP/1.x CONNECT request with an authority-form
// target. Anything else is refused.
func readConnect(br *bufio.Reader) (string, int, *Refusal) {
	total := 0
	var first string
	for {
		line, err := br.ReadSlice('\n')
		total += len(line)
		if total > maxHeaderBytes || errors.Is(err, bufio.ErrBufferFull) {
			return "", 0, refuse(431, "request header too large")
		}
		if err != nil {
			return "", 0, refuse(400, "incomplete request")
		}
		s := strings.TrimRight(string(line), "\r\n")
		if first == "" {
			if s == "" {
				return "", 0, refuse(400, "empty request line")
			}
			first = s
			continue
		}
		if s == "" {
			break
		}
	}
	f := strings.Split(first, " ")
	if len(f) != 3 || !strings.HasPrefix(f[2], "HTTP/1.") {
		return "", 0, refuse(400, "malformed request line")
	}
	if f[0] != "CONNECT" {
		return "", 0, refuse(405, "only CONNECT is supported; set HTTPS_PROXY for HTTPS clients")
	}
	h, ps, err := net.SplitHostPort(f[1])
	if err != nil {
		return "", 0, refuse(400, "target must be host:port")
	}
	port, err := strconv.Atoi(ps)
	// Plain decimal only: Atoi also takes "+443" and "0443".
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != ps {
		return "", 0, refuse(400, "bad port")
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if _, err := netip.ParseAddr(h); err == nil {
		return "", 0, refuse(403, "IP address targets are not allowed")
	}
	if _, _, err := config.ParseAllow(net.JoinHostPort(h, ps)); err != nil {
		return "", 0, refuse(400, "invalid host name")
	}
	return h, port, nil
}

// connect checks the allowlist, resolves the name on the host, refuses
// any forbidden address and dials a vetted address (never the name, so a
// second DNS answer cannot redirect the connection).
func (p *Proxy) connect(ctx context.Context, host string, port int) (net.Conn, *Refusal) {
	allowed := false
	for _, r := range p.Rules {
		if r.Match(host, port) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, refuse(403, "%s:%d is not on the egress allowlist", host, port)
	}
	addrs, err := p.Resolve(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, refuse(502, "cannot resolve %s", host)
	}
	local, err := p.Local()
	if err != nil {
		return nil, refuse(502, "cannot read this computer's own addresses")
	}
	var ok []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if Forbidden(a) || local[a] {
			// One bad answer taints the name: refuse rather than pick
			// around it (DNS rebinding, split-horizon names).
			return nil, refuse(403, "%s resolves to a host or private address (%s)", host, a)
		}
		ok = append(ok, a)
	}
	if p.Upstream != "" {
		return p.viaUpstream(ctx, host, port)
	}
	var last error
	for _, a := range ok {
		c, err := p.Dial(ctx, netip.AddrPortFrom(a, uint16(port)).String())
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, refuse(502, "cannot connect to %s:%d: %v", host, port, last)
}

// viaUpstream opens a CONNECT tunnel through the configured host proxy.
// The name was vetted against the host resolver first (D-029).
func (p *Proxy) viaUpstream(ctx context.Context, host string, port int) (net.Conn, *Refusal) {
	c, err := p.Dial(ctx, p.Upstream)
	if err != nil {
		return nil, refuse(502, "upstream proxy unavailable")
	}
	if d, ok := ctx.Deadline(); ok {
		c.SetDeadline(d)
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		c.Close()
		return nil, refuse(502, "upstream proxy unavailable")
	}
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.") || len(status) < 12 || status[9:12] != "200" {
		c.Close()
		return nil, refuse(502, "upstream proxy refused %s", target)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			c.Close()
			return nil, refuse(502, "upstream proxy refused %s", target)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if br.Buffered() > 0 { // a proxy must not send tunnel data before the client
		c.Close()
		return nil, refuse(502, "upstream proxy sent unexpected data")
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

// refusers bounds the connections being refused at once; past it a
// connection is closed with no answer.
const refusers = 8

// refuseConn answers a connection that will not be served. Closing a
// socket whose request was never read makes the kernel reset it, and the
// client may then see the reset instead of the answer; so the request is
// read (up to the header limit, for at most a second) before the reply,
// in a goroutine bounded by slots.
func refuseConn(c net.Conn, status int, reason string, slots chan struct{}) {
	select {
	case slots <- struct{}{}:
	default:
		c.Close()
		return
	}
	go func() {
		defer func() { c.Close(); <-slots }()
		c.SetReadDeadline(time.Now().Add(time.Second))
		br := bufio.NewReaderSize(io.LimitReader(c, maxHeaderBytes), 512)
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" || line == "\n" {
				break
			}
		}
		reply(c, status, reason)
	}()
}

func defaultResolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func reply(c net.Conn, status int, reason string) {
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	body := "gitbox egress: " + reason + "\n"
	fmt.Fprintf(c, "HTTP/1.1 %d %s\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, statusText(status), len(body), body)
}

func statusText(s int) string {
	switch s {
	case 400:
		return "Bad Request"
	case 403:
		return "Forbidden"
	case 405:
		return "Method Not Allowed"
	case 431:
		return "Request Header Fields Too Large"
	case 502:
		return "Bad Gateway"
	case 429:
		return "Too Many Requests"
	case 503:
		return "Service Unavailable"
	}
	return "Error"
}

// splice copies both ways until both sides are done. If no byte moves
// either way for idle, it closes both connections.
func splice(a, b net.Conn, idle time.Duration) {
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, activity{src, &last})
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	tick := time.NewTicker(max(idle/4, time.Millisecond))
	defer tick.Stop()
	for running := 2; running > 0; {
		select {
		case <-done:
			running--
		case <-tick.C:
			if time.Since(time.Unix(0, last.Load())) > idle {
				a.Close()
				b.Close()
			}
		}
	}
}

// activity records the time of every read that returned bytes.
type activity struct {
	r    io.Reader
	last *atomic.Int64
}

func (a activity) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.last.Store(time.Now().UnixNano())
	}
	return n, err
}

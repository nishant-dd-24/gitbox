package broker

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Push policy (DECISIONS D-039). The broker reads the command list at the
// start of every git-receive-pack request and refuses the whole push if a
// command breaks the policy. It never rewrites the request: the bytes it
// read are forwarded unchanged, followed by the rest of the body.
//
// Allowed: creating or updating a branch (refs/heads/*) and creating a tag
// (refs/tags/*), where the old object id is the one GitHub advertised for
// that ref in this session (zero for a ref that did not exist). Refused:
// deletions, updating or deleting a tag, refs/gitbox/* and every other
// namespace, any branch under refs/heads/gitbox/recovery/ (D-052), and a
// stale old object id. A one-use Grant, created by the
// user through Gitbox's own interface on the host, allows exactly one
// command that the policy would refuse.
//
// Not detected: a non-fast-forward update of a branch (a force push). The
// old object id matches; telling whether the new commit descends from it
// needs the pack, which is not parsed.

// Limits on what is read before forwarding.
const (
	maxCommands   = 1000
	maxPktLen     = 65520
	maxAdvertBody = 64 << 20
)

// Command is one ref update of a push.
type Command struct {
	Old, New, Ref string
}

func (c Command) String() string {
	ref := c.Ref
	if checkRef(ref) != nil {
		ref = strconv.Quote(ref)
	}
	return fmt.Sprintf("%s %s..%s", ref, short(c.Old), short(c.New))
}

func short(oid string) string {
	if isZero(oid) {
		return "(none)"
	}
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

// Grant allows one command the policy would refuse, once.
type Grant struct {
	Ref, Old, New string
}

// Refusal says why one command was refused.
type Refusal struct {
	Command Command
	Reason  string
}

// PushRefused is the structured error for a refused push; the user's
// interface can explain each refusal.
type PushRefused struct {
	Refusals []Refusal
}

func (e *PushRefused) Error() string {
	parts := make([]string, len(e.Refusals))
	for i, r := range e.Refusals {
		parts[i] = r.Command.Ref + ": " + r.Reason
	}
	return "push refused: " + strings.Join(parts, "; ")
}

// policy is the per-session push state.
type policy struct {
	mu         sync.Mutex
	advertised map[string]string // ref -> oid from the latest receive-pack advertisement
	seen       bool              // an advertisement has been read
	grants     []Grant
}

// AddGrant records a one-use exception for one command. Only Gitbox's own
// host-side interface calls it; nothing in the sandbox can reach it.
func (b *Broker) AddGrant(g Grant) error {
	if err := checkRef(g.Ref); err != nil {
		return err
	}
	if !isOID(g.Old) || !isOID(g.New) || len(g.Old) != len(g.New) {
		return errors.New("a grant needs the old and new object ids")
	}
	b.push.mu.Lock()
	defer b.push.mu.Unlock()
	b.push.grants = append(b.push.grants, g)
	return nil
}

// ClearGrants takes back the grants that no push has used.
func (b *Broker) ClearGrants() {
	b.push.mu.Lock()
	defer b.push.mu.Unlock()
	b.push.grants = nil
}

// recordAdvert replaces the advertised refs with those in a receive-pack
// advertisement.
func (p *policy) recordAdvert(body []byte) error {
	refs, err := ParseAdvert(bytes.NewReader(body))
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.advertised, p.seen = refs, true
	return nil
}

// check evaluates every command; when all pass it consumes the grants
// they used. It returns nil or a *PushRefused.
func (p *policy) check(cmds []Command) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var refusals []Refusal
	var used []int
	for _, c := range cmds {
		if i := p.grantFor(c, used); i >= 0 {
			used = append(used, i)
			continue
		}
		if why := p.reason(c); why != "" {
			refusals = append(refusals, Refusal{c, why})
		}
	}
	if len(refusals) > 0 {
		return &PushRefused{refusals}
	}
	if len(used) > 0 {
		keep := p.grants[:0:0]
		for i, g := range p.grants {
			if !slices.Contains(used, i) {
				keep = append(keep, g)
			}
		}
		p.grants = keep
	}
	return nil
}

func (p *policy) grantFor(c Command, used []int) int {
	for i, g := range p.grants {
		if g.Ref == c.Ref && g.Old == c.Old && g.New == c.New {
			if !slices.Contains(used, i) {
				return i
			}
		}
	}
	return -1
}

func (p *policy) reason(c Command) string {
	if err := checkRef(c.Ref); err != nil {
		return err.Error()
	}
	if isZero(c.New) {
		return "deleting a ref is not allowed from the sandbox"
	}
	adv, exists := p.advertised[c.Ref]
	switch {
	case strings.HasPrefix(c.Ref, "refs/heads/gitbox/recovery/"):
		return "recovery branches are created only by 'gitbox recover upload'"
	case strings.HasPrefix(c.Ref, "refs/heads/"):
	case strings.HasPrefix(c.Ref, "refs/tags/"):
		if exists || !isZero(c.Old) {
			return "changing an existing tag is not allowed from the sandbox"
		}
	case strings.HasPrefix(c.Ref, "refs/gitbox/"):
		return "refs/gitbox/ is written only by Gitbox itself"
	default:
		return "only branches (refs/heads/) and new tags (refs/tags/) can be pushed"
	}
	if !p.seen {
		return "GitHub's list of refs was not read in this session"
	}
	if !exists {
		adv = zeroFor(c.Old)
	}
	if c.Old != adv {
		return "stale: the ref changed on GitHub since it was read (fetch first)"
	}
	return ""
}

// checkRef accepts a ref name git itself would accept under refs/, and
// nothing that could mislead a terminal or a log.
func checkRef(ref string) error {
	bad := errors.New("not a valid ref name")
	if len(ref) > 1024 || !strings.HasPrefix(ref, "refs/") || strings.HasSuffix(ref, "/") ||
		strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") || strings.Contains(ref, "/.") {
		return bad
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`~^:?*[\`, c) >= 0 {
			return bad
		}
	}
	return nil
}

func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

func isZero(s string) bool { return strings.Trim(s, "0") == "" }

func zeroFor(oid string) string { return strings.Repeat("0", len(oid)) }

// readPkt reads one pkt-line. It returns flush == true for "0000".
func readPkt(r *bufio.Reader, raw *bytes.Buffer) (payload []byte, flush bool, err error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, false, errUnexpected(err)
	}
	if raw != nil {
		raw.Write(hdr[:])
	}
	n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
	if err != nil {
		return nil, false, errors.New("malformed pkt-line length")
	}
	switch {
	case n == 0:
		return nil, true, nil
	case n < 4 || n > maxPktLen:
		return nil, false, errors.New("pkt-line length out of range")
	}
	payload = make([]byte, n-4)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, false, errUnexpected(err)
	}
	if raw != nil {
		raw.Write(payload)
	}
	return payload, false, nil
}

func errUnexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// PushRequest is the start of a git-receive-pack request.
type PushRequest struct {
	Commands     []Command
	Capabilities []string
	Raw          []byte // the bytes read, forwarded unchanged before the rest
}

// ReadCommands reads the command list of a git-receive-pack request (any
// shallow lines, the commands, the flush).
func ReadCommands(r *bufio.Reader) (*PushRequest, error) {
	var raw bytes.Buffer
	req := &PushRequest{}
	cmds := req.Commands
	for {
		p, flush, err := readPkt(r, &raw)
		if err != nil {
			return nil, err
		}
		if flush {
			break
		}
		line := strings.TrimSuffix(string(p), "\n")
		if len(cmds) == 0 {
			if strings.HasPrefix(line, "push-cert") {
				return nil, errors.New("signed pushes are not supported")
			}
			if oid, ok := strings.CutPrefix(line, "shallow "); ok {
				if !isOID(oid) {
					return nil, errors.New("malformed shallow line")
				}
				continue
			}
			var caps string
			line, caps, _ = strings.Cut(line, "\x00")
			req.Capabilities = strings.Fields(caps)
		}
		f := strings.Split(line, " ")
		if len(f) != 3 || !isOID(f[0]) || !isOID(f[1]) || len(f[0]) != len(f[1]) {
			return nil, errors.New("malformed push command")
		}
		cmds = append(cmds, Command{Old: f[0], New: f[1], Ref: f[2]})
		if len(cmds) > maxCommands {
			return nil, errors.New("too many ref updates in one push")
		}
	}
	if len(cmds) == 0 {
		return nil, errors.New("push without commands")
	}
	req.Commands, req.Raw = cmds, raw.Bytes()
	return req, nil
}

// Sideband reports whether the client asked for side-band-64k.
func (r *PushRequest) Sideband() bool {
	return slices.Contains(r.Capabilities, "side-band-64k")
}

// ParseAdvert reads a git-receive-pack ref advertisement (smart HTTP,
// protocol v0 or v1) and returns the advertised refs.
func ParseAdvert(r io.Reader) (map[string]string, error) {
	br := bufio.NewReader(r)
	p, flush, err := readPkt(br, nil)
	if err != nil {
		return nil, err
	}
	if flush || string(p) != "# service=git-receive-pack\n" {
		return nil, errors.New("not a receive-pack advertisement")
	}
	if _, flush, err := readPkt(br, nil); err != nil || !flush {
		return nil, errors.New("malformed advertisement header")
	}
	refs := map[string]string{}
	first := true
	for {
		p, flush, err := readPkt(br, nil)
		if err != nil {
			return nil, err
		}
		if flush {
			return refs, nil
		}
		line := strings.TrimSuffix(string(p), "\n")
		if first {
			first = false
			if line == "version 1" {
				first = true
				continue
			}
			line, _, _ = strings.Cut(line, "\x00")
		}
		oid, ref, ok := strings.Cut(line, " ")
		if !ok || !isOID(oid) {
			return nil, errors.New("malformed advertised ref")
		}
		if ref == "capabilities^{}" && isZero(oid) {
			continue // an empty repository
		}
		if strings.HasPrefix(ref, ".have") {
			continue
		}
		if len(refs) >= 1<<20 {
			return nil, errors.New("too many advertised refs")
		}
		refs[ref] = oid
	}
}

// refusalResult is the receive-pack answer that makes git print each
// refusal next to its ref ("! [remote rejected] ref (reason)") and the
// explanation as "remote:" lines. sideband says whether the client asked
// for side-band-64k.
func refusalResult(e *PushRefused, cmds []Command, sideband bool) []byte {
	why := map[string]string{}
	for _, r := range e.Refusals {
		why[r.Command.Ref] = r.Reason
	}
	var report bytes.Buffer
	pkt(&report, "unpack ok\n")
	for _, c := range cmds {
		reason := why[c.Ref]
		if reason == "" {
			reason = "another ref in this push was refused"
		}
		ref := c.Ref
		if checkRef(ref) != nil {
			ref = strconv.Quote(ref)
		}
		pkt(&report, "ng "+ref+" gitbox: "+reason+"\n")
	}
	report.WriteString("0000")
	if !sideband {
		return report.Bytes()
	}
	var out bytes.Buffer
	for _, r := range e.Refusals {
		band(&out, 2, []byte("gitbox: refused "+r.Command.String()+": "+r.Reason+"\n"))
	}
	b := report.Bytes()
	for len(b) > 0 {
		n := min(len(b), maxPktLen-5)
		band(&out, 1, b[:n])
		b = b[n:]
	}
	out.WriteString("0000")
	return out.Bytes()
}

func pkt(w *bytes.Buffer, s string) {
	fmt.Fprintf(w, "%04x%s", len(s)+4, s)
}

func band(w *bytes.Buffer, ch byte, p []byte) {
	fmt.Fprintf(w, "%04x", len(p)+5)
	w.WriteByte(ch)
	w.Write(p)
}

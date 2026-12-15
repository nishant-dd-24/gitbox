package broker

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
)

var (
	zero = strings.Repeat("0", 40)
	oidA = strings.Repeat("a", 40)
	oidB = strings.Repeat("b", 40)
	oidC = strings.Repeat("c", 40)
)

func pktLine(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// pushBody is a receive-pack request's command list as git sends it: the
// first command carries the capabilities after a NUL, no newline.
func pushBody(cmds []Command, caps string) string {
	var b strings.Builder
	for i, c := range cmds {
		line := c.Old + " " + c.New + " " + c.Ref
		if i == 0 {
			line += "\x00" + caps
		}
		b.WriteString(pktLine(line))
	}
	return b.String() + "0000"
}

func advertBody(refs map[string]string) string {
	var b strings.Builder
	b.WriteString(pktLine("# service=git-receive-pack\n") + "0000")
	names := make([]string, 0, len(refs))
	for r := range refs {
		names = append(names, r)
	}
	sort.Strings(names)
	if len(names) == 0 {
		b.WriteString(pktLine(zero + " capabilities^{}\x00report-status side-band-64k\n"))
	}
	for i, r := range names {
		line := refs[r] + " " + r
		if i == 0 {
			line += "\x00report-status delete-refs side-band-64k"
		}
		b.WriteString(pktLine(line + "\n"))
	}
	return b.String() + "0000"
}

// advertise makes the fake GitHub answer one receive-pack advertisement.
func (h *harness) advertise(refs map[string]string) {
	h.t.Helper()
	h.reply = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
		io.WriteString(w, advertBody(refs))
	}
	resp, body := h.do("GET", "/octo/hello.git/info/refs?service=git-receive-pack", nil, "")
	if resp.StatusCode != 200 || body != advertBody(refs) {
		h.t.Fatalf("advertisement: %d %q", resp.StatusCode, body)
	}
}

func TestReadCommands(t *testing.T) {
	body := pktLine("shallow "+oidC) + pushBody([]Command{{oidA, oidB, "refs/heads/main"}, {zero, oidC, "refs/tags/v1"}}, "report-status side-band-64k agent=git/2.50.1") + "PACK..."
	br := bufio.NewReader(strings.NewReader(body))
	req, err := ReadCommands(br)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Commands) != 2 || req.Commands[0] != (Command{oidA, oidB, "refs/heads/main"}) || req.Commands[1].Ref != "refs/tags/v1" {
		t.Fatalf("%+v", req.Commands)
	}
	if !req.Sideband() {
		t.Error("side-band-64k not seen")
	}
	rest, _ := io.ReadAll(br)
	if string(req.Raw)+string(rest) != body {
		t.Fatal("the bytes read and the rest do not add up to the request")
	}
	sha256 := strings.Repeat("1", 64)
	if _, err := ReadCommands(bufio.NewReader(strings.NewReader(pushBody([]Command{{sha256, sha256, "refs/heads/x"}}, "")))); err != nil {
		t.Errorf("sha256 ids: %v", err)
	}
	for name, bad := range map[string]string{
		"empty":         "",
		"flush only":    "0000",
		"bad length":    "zzzz",
		"short length":  "0003",
		"truncated":     "0040" + oidA,
		"no flush":      pktLine(oidA + " " + oidB + " refs/heads/x"),
		"two fields":    pushBody([]Command{{oidA, oidB, ""}}, "")[:0] + pktLine(oidA+" refs/heads/x") + "0000",
		"bad oid":       pktLine("xyz "+oidB+" refs/heads/x") + "0000",
		"mixed lengths": pktLine(oidA+" "+sha256+" refs/heads/x") + "0000",
		"push cert":     pktLine("push-cert\x00report-status") + "0000",
		"bad shallow":   pktLine("shallow nope") + "0000",
	} {
		if _, err := ReadCommands(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestParseAdvert(t *testing.T) {
	refs := map[string]string{"refs/heads/main": oidA, "refs/tags/v1": oidB}
	got, err := ParseAdvert(strings.NewReader(advertBody(refs)))
	if err != nil || len(got) != 2 || got["refs/heads/main"] != oidA || got["refs/tags/v1"] != oidB {
		t.Fatalf("%v %v", got, err)
	}
	empty, err := ParseAdvert(strings.NewReader(advertBody(nil)))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty repository: %v %v", empty, err)
	}
	v1 := pktLine("# service=git-receive-pack\n") + "0000" + pktLine("version 1\n") + pktLine(oidA+" refs/heads/main\x00report-status\n") + pktLine(oidC+" .have\n") + "0000"
	got, err = ParseAdvert(strings.NewReader(v1))
	if err != nil || len(got) != 1 || got["refs/heads/main"] != oidA {
		t.Fatalf("version 1: %v %v", got, err)
	}
	for name, bad := range map[string]string{
		"upload-pack": pktLine("# service=git-upload-pack\n") + "0000" + "0000",
		"no refs end": pktLine("# service=git-receive-pack\n") + "0000" + pktLine(oidA+" refs/heads/main\n"),
		"bad oid":     pktLine("# service=git-receive-pack\n") + "0000" + pktLine("nope refs/heads/main\n") + "0000",
	} {
		if _, err := ParseAdvert(strings.NewReader(bad)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPolicy(t *testing.T) {
	p := &policy{}
	if err := p.recordAdvert([]byte(advertBody(map[string]string{"refs/heads/main": oidA, "refs/tags/v1": oidA, "refs/gitbox/recovery/1": oidA, "refs/heads/gitbox/recovery/x": oidA}))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		cmd  Command
		ok   bool
	}{
		{"update branch", Command{oidA, oidB, "refs/heads/main"}, true},
		{"create branch", Command{zero, oidB, "refs/heads/feature/x"}, true},
		{"create tag", Command{zero, oidB, "refs/tags/v2"}, true},
		{"delete branch", Command{oidA, zero, "refs/heads/main"}, false},
		{"stale update", Command{oidC, oidB, "refs/heads/main"}, false},
		{"create over existing", Command{zero, oidB, "refs/heads/main"}, false},
		{"update missing branch", Command{oidC, oidB, "refs/heads/gone"}, false},
		{"move tag", Command{oidA, oidB, "refs/tags/v1"}, false},
		{"delete tag", Command{oidA, zero, "refs/tags/v1"}, false},
		{"recovery ref", Command{oidA, oidB, "refs/gitbox/recovery/1"}, false},
		{"new gitbox ref", Command{zero, oidB, "refs/gitbox/other"}, false},
		{"create recovery branch", Command{zero, oidB, "refs/heads/gitbox/recovery/1a2b3c4d5e6f7089/20261215T204734Z-09d55502"}, false},
		{"update recovery branch", Command{oidA, oidB, "refs/heads/gitbox/recovery/x"}, false},
		{"branch named like recovery", Command{zero, oidB, "refs/heads/gitbox/recoveryx"}, true},
		{"notes", Command{zero, oidB, "refs/notes/commits"}, false},
		{"pull ref", Command{zero, oidB, "refs/pull/1/head"}, false},
		{"bare name", Command{zero, oidB, "main"}, false},
		{"dot dot", Command{zero, oidB, "refs/heads/a..b"}, false},
		{"control char", Command{zero, oidB, "refs/heads/a\x1bb"}, false},
		{"lock suffix", Command{zero, oidB, "refs/heads/a.lock"}, false},
	} {
		err := p.check([]Command{c.cmd})
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		var pr *PushRefused
		if err != nil && (!errors.As(err, &pr) || len(pr.Refusals) != 1 || pr.Refusals[0].Reason == "") {
			t.Errorf("%s: unstructured refusal %v", c.name, err)
		}
	}
	// One bad command refuses the whole push.
	if err := p.check([]Command{{oidA, oidB, "refs/heads/main"}, {oidA, zero, "refs/heads/main"}}); err == nil {
		t.Error("a push with one deletion was accepted")
	}
}

func TestPolicyWithoutAdvertisement(t *testing.T) {
	p := &policy{}
	if err := p.check([]Command{{zero, oidB, "refs/heads/main"}}); err == nil {
		t.Fatal("push accepted before GitHub's refs were read")
	}
}

func TestGrantsAreOneUse(t *testing.T) {
	b := &Broker{}
	if err := b.push.recordAdvert([]byte(advertBody(map[string]string{"refs/heads/main": oidA}))); err != nil {
		t.Fatal(err)
	}
	del := Command{oidA, zero, "refs/heads/main"}
	if err := b.AddGrant(Grant{Ref: del.Ref, Old: del.Old, New: del.New}); err != nil {
		t.Fatal(err)
	}
	if err := b.push.check([]Command{{oidA, zero, "refs/heads/other"}}); err == nil {
		t.Fatal("a grant for one ref allowed another")
	}
	if err := b.push.check([]Command{{oidB, zero, "refs/heads/main"}}); err == nil {
		t.Fatal("a grant allowed other object ids")
	}
	if err := b.push.check([]Command{del}); err != nil {
		t.Fatalf("granted command refused: %v", err)
	}
	if err := b.push.check([]Command{del}); err == nil {
		t.Fatal("grant used twice")
	}
	// A recovery branch is created only through a grant, and only once.
	rec := Command{zero, oidB, "refs/heads/gitbox/recovery/1a2b3c4d5e6f7089/20261215T204734Z-09d55502"}
	if err := b.push.check([]Command{rec}); err == nil {
		t.Fatal("recovery branch created without a grant")
	}
	if err := b.AddGrant(Grant{Ref: rec.Ref, Old: rec.Old, New: rec.New}); err != nil {
		t.Fatal(err)
	}
	if err := b.push.check([]Command{{zero, oidC, rec.Ref}}); err == nil {
		t.Fatal("a recovery grant allowed another commit")
	}
	if err := b.push.check([]Command{rec}); err != nil {
		t.Fatalf("granted recovery branch refused: %v", err)
	}
	if err := b.push.check([]Command{rec}); err == nil {
		t.Fatal("recovery grant used twice")
	}
	for _, g := range []Grant{{"main", oidA, zero}, {"refs/heads/x", "nope", zero}, {"refs/heads/x", oidA, strings.Repeat("0", 64)}} {
		if b.AddGrant(g) == nil {
			t.Errorf("grant %+v accepted", g)
		}
	}
}

func TestRefusalResult(t *testing.T) {
	cmds := []Command{{oidA, zero, "refs/heads/main"}, {zero, oidB, "refs/heads/ok"}}
	e := &PushRefused{[]Refusal{{cmds[0], "deleting a ref is not allowed from the sandbox"}}}
	plain := string(refusalResult(e, cmds, false))
	want := pktLine("unpack ok\n") + pktLine("ng refs/heads/main gitbox: deleting a ref is not allowed from the sandbox\n") +
		pktLine("ng refs/heads/ok gitbox: another ref in this push was refused\n") + "0000"
	if plain != want {
		t.Fatalf("report:\n%q\nwant\n%q", plain, want)
	}
	// With side-band-64k the report travels on band 1 and the reason on
	// band 2; demultiplexed, band 1 is the same report.
	r := bufio.NewReader(bytes.NewReader(refusalResult(e, cmds, true)))
	var band1, band2 bytes.Buffer
	for {
		p, flush, err := readPkt(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		if flush {
			break
		}
		switch p[0] {
		case 1:
			band1.Write(p[1:])
		case 2:
			band2.Write(p[1:])
		default:
			t.Fatalf("band %d", p[0])
		}
	}
	if band1.String() != want || !strings.Contains(band2.String(), "gitbox: refused refs/heads/main") {
		t.Fatalf("band 1 %q band 2 %q", band1.String(), band2.String())
	}
}

func TestBrokerRefusesPushWithoutForwarding(t *testing.T) {
	h := newHarness(t, true)
	var refused *PushRefused
	h.b.Refused = func(p *PushRefused) { refused = p }
	h.advertise(map[string]string{"refs/heads/main": oidA})
	body := pushBody([]Command{{oidA, zero, "refs/heads/main"}}, "report-status side-band-64k") + "PACKDATA"
	resp, out := h.do("POST", "/octo/hello.git/git-receive-pack",
		map[string]string{"Content-Type": "application/x-git-receive-pack-request"}, body)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-git-receive-pack-result" || !strings.Contains(out, "ng refs/heads/main gitbox: deleting") {
		t.Fatalf("%d %v %q", resp.StatusCode, resp.Header, out)
	}
	if len(h.got) != 1 {
		t.Fatalf("refused push reached GitHub: %+v", h.got[1:])
	}
	if refused == nil || refused.Refusals[0].Command.Ref != "refs/heads/main" {
		t.Fatalf("refusal not reported: %+v", refused)
	}
	for name, hdr := range map[string]map[string]string{
		"gzip": {"Content-Type": "application/x-git-receive-pack-request", "Content-Encoding": "gzip"},
	} {
		resp, _ := h.do("POST", "/octo/hello.git/git-receive-pack", hdr, body)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	resp, _ = h.do("POST", "/octo/hello.git/git-receive-pack", map[string]string{"Content-Type": "application/x-git-receive-pack-request"}, "PACKDATA")
	if resp.StatusCode != http.StatusForbidden || len(h.got) != 1 {
		t.Fatalf("malformed push: %d, %d upstream requests", resp.StatusCode, len(h.got))
	}
}

func FuzzReadCommands(f *testing.F) {
	f.Add([]byte(pushBody([]Command{{oidA, oidB, "refs/heads/main"}}, "report-status side-band-64k") + "PACK"))
	f.Add([]byte(pktLine("shallow "+oidC) + pushBody([]Command{{zero, oidB, "refs/tags/v1"}}, "")))
	f.Add([]byte("0000"))
	f.Add([]byte("fff0"))
	f.Fuzz(func(t *testing.T, b []byte) {
		br := bufio.NewReader(bytes.NewReader(b))
		req, err := ReadCommands(br)
		if err != nil {
			return
		}
		if len(req.Commands) == 0 || len(req.Commands) > maxCommands {
			t.Fatalf("%d commands", len(req.Commands))
		}
		rest, _ := io.ReadAll(br)
		if !bytes.Equal(append(append([]byte{}, req.Raw...), rest...), b) {
			t.Fatal("bytes lost or changed")
		}
		p := &policy{seen: true, advertised: map[string]string{}}
		_ = p.check(req.Commands)
		e := &PushRefused{[]Refusal{{req.Commands[0], "x"}}}
		_ = refusalResult(e, req.Commands, true)
	})
}

func FuzzParseAdvert(f *testing.F) {
	f.Add([]byte(advertBody(map[string]string{"refs/heads/main": oidA})))
	f.Add([]byte(advertBody(nil)))
	f.Fuzz(func(t *testing.T, b []byte) {
		refs, err := ParseAdvert(bytes.NewReader(b))
		if err != nil {
			return
		}
		for _, oid := range refs {
			if !isOID(oid) {
				t.Fatalf("object id %q accepted", oid)
			}
		}
	})
}

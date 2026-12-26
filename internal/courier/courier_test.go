package courier

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
)

// fakeToken has the form of a GitHub App's. It opens nothing.
const fakeToken = "ghu_FAKEfakeFAKEfake0123456789"

const zeros = "0000000000000000000000000000000000000000"

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// fake is GitHub, as far as the courier knows it.
type fake struct {
	*httptest.Server
	mu      sync.Mutex
	tokens  []string // answers to the token request, in order
	seen    []string // requests, with the credential's place
	works   bool     // the credential is accepted
	pushed  []byte
	fetched []byte
	repos   []string       // what the app may open; octo/web without any
	sizes   map[string]int // of some of them; GitHub says nothing of the others
	all     bool           // the app may open all of the account's
	hold    chan struct{}  // git-upload-pack waits for it
	big     []byte         // what git-upload-pack answers
}

func newFake(t *testing.T) *fake {
	f := &fake{works: true, tokens: []string{`{"access_token":"` + fakeToken + `","token_type":"bearer","scope":"","expires_in":28800}`}}
	f.Server = httptest.NewServer(f)
	old := github
	github.Endpoints = auth.Endpoints{DeviceCode: f.URL + "/device", AccessToken: f.URL + "/token", API: f.URL + "/api"}
	github.Git = f.URL
	github.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(5 * time.Millisecond):
			return nil
		}
	}
	t.Cleanup(func() { f.Close(); github = old })
	return f
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	who := "nobody"
	if a := r.Header.Get("Authorization"); a != "" {
		who = "signed in"
		if !f.works {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	f.seen = append(f.seen, r.Method+" "+r.URL.RequestURI()+" "+who)
	switch r.URL.Path {
	case "/device":
		io.WriteString(w, `{"device_code":"dev-123","user_code":"ABCD-1234","verification_uri":"`+f.URL+`/login/device","expires_in":900,"interval":1}`)
	case "/token":
		a := f.tokens[0]
		if len(f.tokens) > 1 {
			f.tokens = f.tokens[1:]
		}
		io.WriteString(w, a)
	case "/api/repos/octo/web":
		io.WriteString(w, `{"id":42,"full_name":"octo/web"}`)
	case "/api/user/installations":
		if f.repos != nil && len(f.repos) == 0 {
			io.WriteString(w, `{"total_count":0,"installations":[]}`)
			return
		}
		selection := "selected"
		if f.all {
			selection = "all"
		}
		fmt.Fprintf(w, `{"total_count":1,"installations":[{"id":5,"repository_selection":%q,"account":{"id":7}}]}`, selection)
	case "/api/user/installations/5/repositories":
		if f.repos != nil {
			type repo struct {
				ID   int    `json:"id"`
				Name string `json:"full_name"`
				Size *int   `json:"size,omitempty"`
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			var some []repo
			for i := (page - 1) * 100; i < min(page*100, len(f.repos)); i++ {
				one := repo{ID: i + 1, Name: f.repos[i]}
				if n, ok := f.sizes[one.Name]; ok {
					one.Size = &n
				}
				some = append(some, one)
			}
			json.NewEncoder(w).Encode(map[string]any{"total_count": len(f.repos), "repositories": some})
			return
		}
		io.WriteString(w, `{"total_count":1,"repositories":[{"id":42,"full_name":"octo/web"}]}`)
	case "/api/user":
		io.WriteString(w, `{"id":7,"login":"octo-student","name":"Asha\n <Rao>"}`)
	case "/api/credentials/revoke":
		f.works = false
		w.WriteHeader(http.StatusAccepted)
	case "/octo/web.git/info/refs":
		svc := r.URL.Query().Get("service")
		io.WriteString(w, pkt("# service="+svc+"\n")+"0000"+pkt(strings.Repeat("a", 40)+" refs/heads/main\x00report-status\n")+"0000")
	case "/octo/web.git/git-upload-pack":
		f.fetched, _ = io.ReadAll(r.Body)
		if hold := f.hold; hold != nil {
			f.mu.Unlock()
			select {
			case <-hold:
			case <-r.Context().Done():
			}
			f.mu.Lock()
		}
		w.Write(f.big)
	case "/octo/web.git/git-receive-pack":
		f.pushed, _ = io.ReadAll(r.Body)
		io.WriteString(w, "taken")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// serveHere runs a courier in this process.
func serveHere(t *testing.T) (*Client, <-chan error) {
	t.Helper()
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	ended := make(chan error, 1)
	go func() { err := Serve(ir, ow); ow.Close(); ended <- err }()
	c := NewClient(or, iw, func() error { iw.Close(); return nil })
	t.Cleanup(func() {
		c.Close()
		go io.Copy(io.Discard, or)
	})
	return c, ended
}

func openHere(t *testing.T) (*Client, <-chan error) {
	c, ended := serveHere(t)
	if err := c.Open(t.Context(), Settings{Owner: "octo", Repo: "web", ClientID: "Iv1.fake"}); err != nil {
		t.Fatal(err)
	}
	return c, ended
}

func TestSignInAndRevoke(t *testing.T) {
	f := newFake(t)
	var log strings.Builder
	c, ended := openHere(t)
	c.Log = func(s string) { log.WriteString(s + "\n") }
	var code Code
	g, err := c.SignIn(t.Context(), func(c Code) { code = c })
	if err != nil {
		t.Fatal(err)
	}
	if code.UserCode != "ABCD-1234" || code.Address != f.URL+"/login/device" || time.Until(code.Expires) < time.Minute {
		t.Errorf("code %+v", code)
	}
	if g.Kind != auth.KindApp || g.Reach == nil || !g.Reach.Only || g.Who.Login != "octo-student" || g.Who.Name != "Asha Rao" ||
		g.Who.Address() != "7+octo-student@users.noreply.github.com" || !strings.Contains(g.Describe("octo/web"), "It reaches octo/web only.") {
		t.Errorf("%+v %+v", g, g.Reach)
	}
	if _, err := c.SignIn(t.Context(), nil); !IsProblem(err, OutOfOrder) {
		t.Errorf("signing in twice: %v", err)
	}
	r, err := c.Revoke(t.Context())
	if err != nil || r.Result != auth.RevokeConfirmed {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := c.Revoke(t.Context()); !IsProblem(err, NoSignIn) {
		t.Errorf("revoking twice: %v", err)
	}
	// Without the credential it is an ordinary visitor again.
	if err := c.Git(t.Context(), GitRequest{Service: "git-upload-pack", Refs: true}, nil, io.Discard); err != nil {
		t.Error(err)
	}
	if last := f.seen[len(f.seen)-1]; !strings.HasSuffix(last, "nobody") {
		t.Errorf("after the revocation: %s", last)
	}
	if !strings.Contains(log.String(), "reaches 1 repositories") || strings.Contains(log.String(), fakeToken) || strings.Contains(log.String(), "dev-123") {
		t.Errorf("log:\n%s", &log)
	}
	c.Close()
	if err := <-ended; err != nil {
		t.Errorf("the courier ended with %v", err)
	}
	if _, err := c.Revoke(t.Context()); !errors.Is(err, ErrGone) {
		t.Errorf("after the end: %v", err)
	}
}

func TestSignInFails(t *testing.T) {
	f := newFake(t)
	c, _ := openHere(t)
	f.tokens = []string{`{"error":"access_denied"}`}
	if _, err := c.SignIn(t.Context(), nil); !IsProblem(err, Denied) {
		t.Errorf("denied: %v", err)
	}
	// Cancelled while the user types; the next one is a new start.
	f.tokens = []string{`{"error":"authorization_pending"}`}
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := c.SignIn(ctx, func(Code) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	f.tokens = []string{`{"access_token":"` + fakeToken + `","token_type":"bearer","scope":""}`}
	if _, err := c.SignIn(t.Context(), nil); err != nil {
		t.Errorf("then: %v", err)
	}

	c2, _ := serveHere(t)
	if err := c2.Open(t.Context(), Settings{Owner: "octo", Repo: "web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.SignIn(t.Context(), nil); !IsProblem(err, NoClient) {
		t.Errorf("no app configured: %v", err)
	}
	f.Close()
	if _, err := c.SignIn(t.Context(), nil); !IsProblem(err, OutOfOrder) {
		t.Error(err)
	}
	if err := c.Git(t.Context(), GitRequest{Service: "git-upload-pack", Refs: true}, nil, io.Discard); !IsProblem(err, Offline) {
		t.Errorf("GitHub away: %v", err)
	}
}

func TestGitRequests(t *testing.T) {
	f := newFake(t)
	f.big = make([]byte, 3<<20)
	rand.Read(f.big)
	c, _ := openHere(t)
	body := strings.Repeat("0123456789abcdef", 60000)
	var got bytes.Buffer
	if err := c.Git(t.Context(), GitRequest{Service: "git-upload-pack"}, iotest.HalfReader(strings.NewReader(body)), &got); err != nil {
		t.Fatal(err)
	}
	if string(f.fetched) != body || !bytes.Equal(got.Bytes(), f.big) {
		t.Errorf("sent %d of %d bytes, got %d of %d", len(f.fetched), len(body), got.Len(), len(f.big))
	}
	push := GitRequest{Service: "git-receive-pack"}
	if err := c.Git(t.Context(), push, strings.NewReader("0000"), io.Discard); !IsProblem(err, NoSignIn) {
		t.Errorf("a push without a sign-in: %v", err)
	}
	if _, err := c.SignIn(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	old, now := strings.Repeat("a", 40), strings.Repeat("b", 40)
	update := func(old, new, ref string) string {
		return pkt(old+" "+new+" "+ref+"\x00 report-status") + "0000PACK..."
	}
	// The rules of D-039 hold in the courier, whoever asks.
	if err := c.Git(t.Context(), GitRequest{Service: "git-receive-pack", Refs: true}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"deleting a branch": update(old, zeros, "refs/heads/main"),
		"a branch that moved": update(now, old, "refs/heads/main"), "another name": update(zeros, now, "refs/gitbox/x")} {
		if err := c.Git(t.Context(), push, strings.NewReader(body), io.Discard); !IsProblem(err, Refused) || !strings.Contains(err.Error(), "refs/") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.pushed != nil {
		t.Errorf("GitHub got %q", f.pushed)
	}
	got.Reset()
	if err := c.Git(t.Context(), push, strings.NewReader(update(old, now, "refs/heads/main")), &got); err != nil || got.String() != "taken" {
		t.Errorf("%q %v", &got, err)
	}
	if !strings.HasSuffix(string(f.pushed), "PACK...") {
		t.Errorf("GitHub got %q", f.pushed)
	}
	if err := c.Git(t.Context(), GitRequest{Service: "git-evil", Refs: true}, nil, io.Discard); !IsProblem(err, OutOfOrder) {
		t.Errorf("another service: %v", err)
	}
}

// Whatever ends a question early, the next one is answered.
func TestGitCutShort(t *testing.T) {
	f := newFake(t)
	c, _ := openHere(t)
	up := GitRequest{Service: "git-upload-pack"}
	broken := errors.New("git ended")
	if err := c.Git(t.Context(), up, io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(broken)), io.Discard); !errors.Is(err, broken) {
		t.Errorf("the source fails: %v", err)
	}
	f.mu.Lock()
	f.big = make([]byte, 2<<20)
	f.mu.Unlock()
	pr, pw := io.Pipe()
	pr.CloseWithError(broken)
	if err := c.Git(t.Context(), up, strings.NewReader("abc"), pw); !errors.Is(err, broken) {
		t.Errorf("the target fails: %v", err)
	}
	// Withdrawn while GitHub thinks, and while the body is awaited.
	f.mu.Lock()
	f.hold = make(chan struct{})
	f.mu.Unlock()
	for _, body := range []io.Reader{strings.NewReader("abc"), blocked{t.Context()}} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		start := time.Now()
		if err := c.Git(ctx, up, body, io.Discard); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
			t.Errorf("withdrawn: %v after %v", err, time.Since(start))
		}
		cancel()
	}
	close(f.hold)
	var got bytes.Buffer
	if err := c.Git(t.Context(), up, strings.NewReader("abc"), &got); err != nil || got.Len() != len(f.big) {
		t.Errorf("then: %d bytes, %v", got.Len(), err)
	}
	if err := c.Git(t.Context(), GitRequest{Service: "git-upload-pack", Refs: true}, nil, &got); err != nil {
		t.Error(err)
	}
}

type blocked struct{ ctx context.Context }

func (b blocked) Read([]byte) (int, error) { <-b.ctx.Done(); return 0, b.ctx.Err() }

// A courier that hangs does not hold up Gitbox.
func TestHangingCourier(t *testing.T) {
	defer func(d time.Duration) { cancelLimit = d }(cancelLimit)
	cancelLimit = 50 * time.Millisecond
	ir, iw := io.Pipe()
	or, ow := io.Pipe()
	go io.Copy(io.Discard, ir)
	c := NewClient(or, iw, func() error { ow.Close(); return iw.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := c.Open(ctx, Settings{Owner: "octo", Repo: "web"}); !errors.Is(err, context.DeadlineExceeded) || c.Alive() {
		t.Errorf("%v, alive %v", err, c.Alive())
	}
}

// Anything but a question in its place ends the courier.
func TestNotTheProtocol(t *testing.T) {
	newFake(t)
	open := `{"ID":1,"Op":"open","Open":{"Version":3,"Owner":"octo","Repo":"web","ClientID":"","Scopes":null,"Proxy":""}}`
	raw := func(kind byte, s string) string {
		var b bytes.Buffer
		(&frames{w: &b}).send(kind, []byte(s))
		return b.String()
	}
	for name, s := range map[string]string{
		"a piece nobody wants": raw(frameData, "x"), "no JSON": raw(frameAsk, "hello"), "an unknown field": raw(frameAsk, `{"ID":1,"Op":"open","Token":1}`),
		"two values": raw(frameAsk, open+open), "an answer": raw(frameAsk, open) + raw(frameAnswer, "{}"), "a cut frame": raw(frameAsk, open)[:20],
		"too long": "\xff\xff\xff\xffQ",
	} {
		if err := Serve(strings.NewReader(s), io.Discard); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for name, set := range map[string]Settings{"a path": {Owner: "octo", Repo: "../x"}, "dots": {Owner: "octo", Repo: ".."}, "half a name": {Owner: "octo"}} {
		c, _ := serveHere(t)
		if err := c.Open(t.Context(), set); err == nil {
			t.Errorf("opened with %s", name)
		}
		if err := c.Git(t.Context(), GitRequest{Service: "git-upload-pack", Refs: true}, nil, io.Discard); !IsProblem(err, OutOfOrder) {
			t.Errorf("before it is open: %v", err)
		}
	}
}

// A backup branch of the account that is signed in may change, and only
// as the question says; no other branch goes with it.
func TestBackupPushes(t *testing.T) {
	f := newFake(t)
	c, _ := openHere(t)
	const session = "00112233445566aa"
	old, now := strings.Repeat("a", 40), strings.Repeat("b", 40)
	ref := BackupRef(session, 7)
	if s, a, ok := ParseBackupRef(ref); s != session || a != 7 || !ok {
		t.Errorf("%s is read as %s %d %v", ref, s, a, ok)
	}
	for _, r := range []string{"refs/heads/main", ref + "x", ref + "/x", BackupRef("0011", 7), BackupRef(session, 0), "refs/heads/gitbox/recovery/" + session + "/20261224T010203Z-00112233"} {
		if _, _, ok := ParseBackupRef(r); ok {
			t.Errorf("%s counts as a backup", r)
		}
	}
	push := func(b *Backup, old, new, ref string) error {
		f.pushed = nil
		return c.Git(t.Context(), GitRequest{Service: "git-receive-pack", Backup: b}, strings.NewReader(pkt(old+" "+new+" "+ref+"\x00 report-status")+"0000PACK"), io.Discard)
	}
	if err := push(&Backup{session, zeros, now}, zeros, now, ref); !IsProblem(err, NoSignIn) {
		t.Errorf("without a sign-in: %v", err)
	}
	if _, err := c.SignIn(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Git(t.Context(), GitRequest{Service: "git-receive-pack", Refs: true}, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]struct {
		b             *Backup
		old, new, ref string
	}{
		"not said to be a backup": {nil, zeros, now, ref},
		"another account's":       {&Backup{session, zeros, now}, zeros, now, BackupRef(session, 8)},
		"another session's":       {&Backup{session, zeros, now}, zeros, now, BackupRef("ffffffffffffffff", 7)},
		"another commit":          {&Backup{session, zeros, now}, zeros, old, ref},
		"from another commit":     {&Backup{session, old, now}, zeros, now, ref},
		"a deletion not asked":    {&Backup{session, old, now}, old, zeros, ref},
		"the main branch":         {&Backup{session, old, zeros}, old, zeros, "refs/heads/main"},
	} {
		if err := push(try.b, try.old, try.new, try.ref); !IsProblem(err, Refused) || f.pushed != nil {
			t.Errorf("%s: %v, GitHub got %q", name, err, f.pushed)
		}
	}
	if err := push(&Backup{session + "/../../main", zeros, now}, zeros, now, ref); !IsProblem(err, OutOfOrder) || f.pushed != nil {
		t.Errorf("a session that is none: %v", err)
	}
	for name, try := range map[string][2]string{"new": {zeros, now}, "moved": {now, old}, "deleted": {old, zeros}} {
		if err := push(&Backup{session, try[0], try[1]}, try[0], try[1], ref); err != nil || f.pushed == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What was allowed and not used does not stay allowed.
	push(&Backup{session, zeros, now}, zeros, old, ref)
	if err := push(nil, zeros, now, ref); !IsProblem(err, Refused) {
		t.Errorf("an old permission still holds: %v", err)
	}
}

// Signed in before there is a project (S-02): until one is chosen the
// courier lists names and signs out, and nothing else; then it goes to that
// one, and never to another.
func TestChosenLater(t *testing.T) {
	refs := GitRequest{Service: "git-upload-pack", Refs: true}
	begin := func(t *testing.T, signIn bool) (*fake, *Client) {
		f := newFake(t)
		c, _ := serveHere(t)
		if err := c.Open(t.Context(), Settings{ClientID: "Iv1.fake"}); err != nil {
			t.Fatal(err)
		}
		if !signIn {
			return f, c
		}
		g, err := c.SignIn(t.Context(), nil)
		if err != nil || g.Reach != nil || g.Unbound == "" || g.Who.Login != "octo-student" {
			t.Fatalf("%+v %v", g, err)
		}
		return f, c
	}
	asked := func(f *fake, what string) (n int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, s := range f.seen {
			if strings.Contains(s, what) {
				n++
			}
		}
		return n
	}

	t.Run("order", func(t *testing.T) {
		f, c := begin(t, false)
		if _, err := c.List(t.Context()); !IsProblem(err, NoSignIn) {
			t.Errorf("listing for nobody: %v", err)
		}
		if _, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "web"}); !IsProblem(err, NoSignIn) {
			t.Errorf("choosing for nobody: %v", err)
		}
		if _, err := c.SignIn(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		for _, r := range []GitRequest{refs, {Service: "git-receive-pack", Refs: true}, {Service: "git-upload-pack"}} {
			if err := c.Git(t.Context(), r, strings.NewReader("0000"), io.Discard); !IsProblem(err, OutOfOrder) {
				t.Errorf("Git before there is a project: %v", err)
			}
		}
		if n := asked(f, ".git/"); n != 0 {
			t.Errorf("GitHub got %d requests of Git's", n)
		}
		for _, bad := range []Binding{{}, {Owner: "octo"}, {Owner: "octo", Repo: ".."}, {Owner: "octo", Repo: "web.git/../../else"}, {Owner: "octo", Repo: "web\x00"}} {
			if _, err := c.Bind(t.Context(), bad); err == nil {
				t.Errorf("%+v was taken", bad)
			}
		}
		g, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "web"})
		if err != nil || g.Reach == nil || !g.Reach.Only || g.Reach.Names != nil || !strings.Contains(g.Describe("octo/web"), "It reaches octo/web only.") {
			t.Fatalf("%+v %v", g, err)
		}
		for _, b := range []Binding{{Owner: "octo", Repo: "other"}, {Owner: "octo", Repo: "web"}} {
			if _, err := c.Bind(t.Context(), b); !IsProblem(err, OutOfOrder) {
				t.Errorf("choosing twice: %v", err)
			}
		}
		if _, err := c.List(t.Context()); !IsProblem(err, OutOfOrder) {
			t.Errorf("listing afterwards: %v", err)
		}
		if err := c.Git(t.Context(), refs, nil, io.Discard); err != nil {
			t.Error(err)
		}
		if asked(f, "/octo/web.git/info/refs") != 1 || asked(f, "other") != 0 {
			t.Errorf("GitHub got %q", f.seen)
		}
		if r, err := c.Revoke(t.Context()); err != nil || r.Result != auth.RevokeConfirmed {
			t.Errorf("%+v %v", r, err)
		}
		f.works = true
		if _, err := c.SignIn(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "other"}); !IsProblem(err, OutOfOrder) {
			t.Errorf("another one after a new sign-in: %v", err)
		}
	})

	t.Run("bound from the start", func(t *testing.T) {
		newFake(t)
		c, _ := openHere(t)
		if _, err := c.SignIn(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "other"}); !IsProblem(err, OutOfOrder) {
			t.Errorf("another one: %v", err)
		}
	})

	t.Run("nothing chosen", func(t *testing.T) {
		_, c := begin(t, true)
		if r, err := c.Revoke(t.Context()); err != nil || r.Result != auth.RevokeConfirmed {
			t.Errorf("%+v %v", r, err)
		}
	})

	t.Run("looked for first", func(t *testing.T) {
		_, c := begin(t, true)
		if _, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "wbe", Look: true}); !IsProblem(err, Unseen) {
			t.Errorf("one that GitHub does not show: %v", err)
		}
		if _, err := c.Bind(t.Context(), Binding{Owner: "octo", Repo: "web", Look: true}); err != nil {
			t.Errorf("the right one after it: %v", err)
		}
	})

	t.Run("signed out elsewhere", func(t *testing.T) {
		f, c := begin(t, true)
		f.works = false
		if _, err := c.List(t.Context()); !IsProblem(err, SignedOut) {
			t.Error(err)
		}
		if _, err := c.List(t.Context()); !IsProblem(err, NoSignIn) {
			t.Errorf("the credential is still there: %v", err)
		}
	})

	many := make([]string, 250)
	for i := range many {
		many[i] = fmt.Sprintf("octo/project-%d", i)
	}
	for name, c := range map[string]struct{ there, want []string }{
		"none":  {[]string{}, []string{}},
		"one":   {[]string{"octo/web"}, []string{"octo/web"}},
		"many":  {many, many},
		"names": {[]string{"octo/we\u202eb", "octo/a\nb", "octo", "octo/a/b", "octo/..", "octo/Web", "octo/web", "o/ok", "octo/" + strings.Repeat("x", 300)}, []string{"octo/Web", "o/ok"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, cl := begin(t, true)
			f.repos = c.there
			got, err := cl.List(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, r := range got.Repos {
				names = append(names, r.Name)
			}
			if strings.Join(names, " ") != strings.Join(c.want, " ") {
				t.Errorf("%d of %d: %.200q", len(names), len(c.want), names)
			}
			if name != "many" {
				return
			}
			g, err := cl.Bind(t.Context(), Binding{Owner: "octo", Repo: "project-249", Look: true})
			if err != nil || g.Reach == nil || !g.Reach.Includes || g.Reach.Only || g.Reach.Repositories != 250 {
				t.Errorf("%+v %v", g, err)
			}
			if n := asked(f, "/api/repos/"); n != 0 {
				t.Errorf("a listed one was looked for %d times", n)
			}
		})
	}
}

// The list says which projects have no files yet, and whether the app may open
// all of the account's own.
func TestListEmpty(t *testing.T) {
	for _, all := range []bool{true, false} {
		f := newFake(t)
		f.repos = []string{"octo-student/New", "octo-student/Old", "octo-student/Unsaid"}
		f.sizes = map[string]int{"octo-student/New": 0, "octo-student/Old": 12}
		f.all = all
		c, _ := serveHere(t)
		if err := c.Open(t.Context(), Settings{ClientID: "Iv1.fake"}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.SignIn(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		got, err := c.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := []Repo{{Name: "octo-student/New", Empty: true}, {Name: "octo-student/Old"}, {Name: "octo-student/Unsaid"}}
		if !slices.Equal(got.Repos, want) || got.All != all {
			t.Errorf("all %v: %+v", all, got)
		}
	}
}

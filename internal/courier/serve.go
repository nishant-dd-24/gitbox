package courier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/broker"
	"github.com/nishant-dd-24/gitbox/internal/logx"
)

// Place is where the credential goes.
type Place struct {
	auth.Endpoints
	Git       string
	Transport func(proxy string) (http.RoundTripper, error)
	Sleep     func(context.Context, time.Duration) error // nil: really
}

// github is fixed in the program: Gitbox itself cannot have the courier
// send the credential anywhere else. Tests serve another place from their
// own process.
var github = Place{Endpoints: auth.GitHub, Git: "https://github.com",
	Transport: func(proxy string) (http.RoundTripper, error) { return auth.NewTransport(proxy) }}

// extra are operations of the tests' own.
var extra map[string]func(s *server, q *question) (*answer, error)

// server is the courier's side.
type server struct {
	place Place
	out   *frames
	flow  *auth.Flow // nil before opOpen
	tr    http.RoundTripper
	set   Settings
	git   *broker.Broker // nil before there is a repository
	grant *auth.Grant    // of tok
	// names are the repositories that GitHub listed, in lower case; nil
	// before it was asked.
	names map[string]bool
	reach int         // how many they are
	tok   *auth.Token // nil without a sign-in
	who   auth.Account
	// refused is why the last push was not passed on, lost why GitHub's
	// last answer did not come, or not all of it.
	refused *broker.PushRefused
	lost    error
	ended   bool // GitHub does not know the credential any more
	shut    int  // the status with which GitHub refused the request
}

// question is one that is being answered.
type question struct {
	ask
	ctx    context.Context
	cancel context.CancelFunc
	out    *frames
	pieces chan []byte // what frameWant brought; nil is the end
	done   chan struct{}
	rest   []byte
	over   bool
}

// Read reads the question's body.
func (q *question) Read(p []byte) (int, error) {
	if len(q.rest) == 0 && !q.over {
		if err := q.out.send(frameWant, nil); err != nil {
			return 0, err
		}
		select {
		case <-q.ctx.Done():
			return 0, context.Cause(q.ctx)
		case q.rest = <-q.pieces:
			q.over = q.rest == nil
		}
	}
	if q.over {
		return 0, io.EOF
	}
	n := copy(p, q.rest)
	q.rest = q.rest[n:]
	return n, nil
}

// Serve answers the questions that come on in until it ends, which is how
// Gitbox ends the courier, also when Gitbox itself is ended. Then the
// credential is erased.
func Serve(in io.Reader, out io.Writer) error { return ServeAt(github, in, out) }

// ServeAt is Serve for tests, with a GitHub of their own.
func ServeAt(place Place, in io.Reader, out io.Writer) (err error) {
	s := &server{place: place, out: &frames{w: out}}
	var cur *question
	defer func() {
		if cur != nil {
			cur.cancel()
			<-cur.done
		}
		if e := s.wipe(); err == nil {
			err = e
		}
	}()
	for {
		kind, b, err := readFrame(in)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if kind == frameAsk {
			q := &question{out: s.out, pieces: make(chan []byte, 1), done: make(chan struct{})}
			if err := decode(b, &q.ask); err != nil {
				return err
			}
			if cur != nil {
				select {
				case <-cur.done:
				default:
					return errFrame // one at a time
				}
			}
			q.ctx, q.cancel = context.WithCancel(context.Background())
			cur = q
			go s.answer(q)
			continue
		}
		if cur == nil {
			return errFrame
		}
		// What comes for a question that has its answer is dropped.
		switch kind {
		case frameCancel:
			cur.cancel()
		case frameData, frameEnd:
			piece := b
			if kind == frameEnd {
				piece = nil
			} else if len(b) == 0 {
				return errFrame
			}
			select {
			case cur.pieces <- piece:
			case <-cur.done:
			default:
				return errFrame // nobody wanted it
			}
		default:
			return errFrame
		}
	}
}

func (s *server) answer(q *question) {
	a, err := s.do(q)
	if a == nil {
		a = &answer{}
	}
	a.ID = q.ID
	if err != nil {
		a.Problem = problem(q.ctx, err)
	}
	q.cancel()
	// The next question may come as soon as the answer is out.
	close(q.done)
	_ = s.out.json(frameAnswer, a) // a broken pipe ends Serve too
}

// problem puts err into words that may leave the courier: errors of
// internal/auth and internal/broker never hold the credential.
func problem(ctx context.Context, err error) *Problem {
	var p *Problem
	switch {
	case errors.As(err, &p):
		return p
	case ctx.Err() != nil:
		return &Problem{Withdrawn, "it was cancelled"}
	case errors.Is(err, auth.ErrDenied):
		return &Problem{Denied, err.Error()}
	case errors.Is(err, auth.ErrExpired):
		return &Problem{Expired, err.Error()}
	case errors.Is(err, auth.ErrNoClient):
		return &Problem{NoClient, "auth.client_id is not set in config.json"}
	case errors.Is(err, auth.ErrNotAccepted):
		return &Problem{SignedOut, "GitHub no longer accepts the sign-in"}
	case errors.Is(err, auth.ErrUnreachable):
		return &Problem{Offline, logx.Redact(err.Error())}
	}
	return &Problem{"", logx.Redact(err.Error())}
}

func (s *server) do(q *question) (*answer, error) {
	if (q.Op == opOpen) != (s.flow == nil) {
		return nil, &Problem{OutOfOrder, "the courier is opened once, and before anything else"}
	}
	switch q.Op {
	case opOpen:
		return nil, s.open(q.Open)
	case opSignIn:
		return s.signIn(q)
	case opList:
		return s.list(q)
	case opBind:
		return s.bind(q)
	case opGit:
		if s.git == nil {
			return nil, &Problem{OutOfOrder, "no repository is chosen"}
		}
		return nil, s.gitRequest(q)
	case opRevoke:
		return s.revoke(q)
	}
	if f := extra[q.Op]; f != nil {
		return f(s, q)
	}
	return nil, &Problem{OutOfOrder, "the courier does not know that question"}
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (s *server) open(set *Settings) error {
	if set == nil || set.Version != Version {
		return &Problem{OutOfOrder, "the courier is of another version of Gitbox"}
	}
	tr, err := s.place.Transport(set.Proxy)
	if err != nil {
		return err
	}
	log := logx.New(noteLog{s.out}, logx.LevelInfo)
	s.tr = tr
	if set.Owner != "" || set.Repo != "" {
		if err := s.goesTo(set.Owner, set.Repo, log); err != nil {
			return err
		}
	}
	s.set.ClientID, s.set.Scopes = set.ClientID, set.Scopes
	s.flow = &auth.Flow{Log: log, Sleep: s.place.Sleep, ClientID: set.ClientID, Scopes: set.Scopes, Endpoints: s.place.Endpoints,
		HTTP: &http.Client{Transport: tr, CheckRedirect: auth.NoRedirect, Timeout: auth.RequestTimeout}}
	return nil
}

func validName(owner, repo string) error {
	for _, n := range []string{owner, repo} {
		if !nameRE.MatchString(n) || strings.Trim(n, ".") == "" {
			return fmt.Errorf("%q is no name on GitHub", n)
		}
	}
	return nil
}

// goesTo sets the one repository that Git's requests go to.
func (s *server) goesTo(owner, repo string, log *logx.Logger) error {
	if err := validName(owner, repo); err != nil {
		return err
	}
	b := &broker.Broker{Owner: owner, Repo: repo, Upstream: s.place.Git, Transport: s.tr, Log: log,
		Refused: func(p *broker.PushRefused) { s.refused = p }, Lost: func(err error) { s.lost = err }, Ended: func() { s.ended = true }, Shut: func(status int) { s.shut = status }}
	if err := b.Prepare(); err != nil {
		return err
	}
	if s.tok != nil {
		b.Token = s.tok.Secret
	}
	s.set.Owner, s.set.Repo, s.git = owner, repo, b
	return nil
}

// list asks GitHub which repositories the account can open with this app.
// Names that could not be one are left out.
func (s *server) list(q *question) (*answer, error) {
	switch {
	case s.git != nil:
		return nil, &Problem{OutOfOrder, "the repository is chosen already"}
	case s.tok == nil:
		return nil, &Problem{NoSignIn, "there is no sign-in"}
	}
	r, err := s.flow.Reach(q.ctx, s.tok, "", 0, s.who.ID)
	if err != nil {
		return nil, s.lostSignIn(err)
	}
	s.names = map[string]bool{}
	empty := map[string]bool{}
	for _, n := range r.Empty {
		empty[n] = true
	}
	l := &Listed{Repos: []Repo{}, All: r.All}
	for _, n := range r.Names {
		owner, repo, _ := strings.Cut(n, "/")
		if low := strings.ToLower(n); validName(owner, repo) == nil && !s.names[low] {
			s.names[low] = true
			l.Repos = append(l.Repos, Repo{n, empty[n]})
		}
	}
	s.reach = r.Repositories
	return &answer{Listed: l}, nil
}

// lostSignIn erases the credential if err says that it is of no use.
func (s *server) lostSignIn(err error) error {
	if errors.Is(err, auth.ErrNotAccepted) {
		if e := s.wipe(); e != nil {
			return e
		}
	}
	return err
}

// bind chooses the repository, once and for good.
func (s *server) bind(q *question) (*answer, error) {
	b := q.Bind
	switch {
	case b == nil || s.git != nil:
		return nil, &Problem{OutOfOrder, "the repository is chosen once"}
	case s.tok == nil:
		return nil, &Problem{NoSignIn, "there is no sign-in"}
	}
	if err := validName(b.Owner, b.Repo); err != nil {
		return nil, err
	}
	id := b.Owner + "/" + b.Repo
	if b.Look && !s.names[strings.ToLower(id)] {
		switch _, err := s.flow.LookupAs(q.ctx, s.tok, b.Owner, b.Repo); {
		case errors.Is(err, auth.ErrNotVisible):
			return nil, &Problem{Unseen, "GitHub shows no " + id + " to this account"}
		case err != nil:
			return nil, s.lostSignIn(err)
		}
	}
	if err := s.goesTo(b.Owner, b.Repo, s.flow.Log); err != nil {
		return nil, err
	}
	g := s.grant
	if g.Kind == auth.KindApp {
		if s.names != nil {
			in := s.names[strings.ToLower(id)]
			g.Reach = &auth.Reach{Repositories: s.reach, Includes: in, Only: in && s.reach == 1}
		} else {
			s.flow.AskReach(q.ctx, s.tok, g, id)
		}
	}
	return &answer{Grant: g}, nil
}

func (s *server) signIn(q *question) (*answer, error) {
	if s.tok != nil {
		return nil, &Problem{OutOfOrder, "already signed in"}
	}
	tok, g, err := s.flow.SignIn(q.ctx, s.set.Owner, s.set.Repo, func(c *auth.Code) {
		if c != nil {
			_ = s.out.json(frameNote, note{Code: &Code{UserCode: c.UserCode, Address: c.VerificationURI, Expires: c.Expires}})
		}
	})
	if err != nil {
		return nil, err
	}
	// The backups and the checkpoints need to know, so it asks again.
	for try := 1; ; try++ {
		if err = s.flow.WhoAmI(q.ctx, tok, g); err == nil || try == 3 || q.ctx.Err() != nil || s.flow.Pause(q.ctx, time.Second) != nil {
			break
		}
	}
	if err != nil && q.ctx.Err() == nil {
		g.WhoProblem = err.Error()
	}
	s.tok, s.grant, s.who = tok, g, g.Who
	if s.git != nil {
		s.git.Token = tok.Secret
	}
	return &answer{Grant: g}, nil
}

// revoke asks once: GitHub sends the user a message each time.
func (s *server) revoke(q *question) (*answer, error) {
	if s.tok == nil {
		return nil, &Problem{NoSignIn, "there is no sign-in"}
	}
	r, err := s.flow.Revoke(q.ctx, s.tok)
	a := &answer{Revoked: &Revoked{Result: r}}
	if err != nil {
		a.Revoked.Why = logx.Redact(err.Error())
	}
	return a, s.wipe()
}

// wipe erases the credential.
func (s *server) wipe() error {
	if s.tok == nil {
		return nil
	}
	err := s.tok.Secret.Wipe()
	s.tok, s.grant, s.names, s.who = nil, nil, nil, auth.Account{}
	if s.git != nil {
		s.git.Token = nil
	}
	return err
}

// wholeRequest is Git's http.postBuffer.
const wholeRequest = 1 << 20

// gitRequest sends one request of Git's through the same checks as on
// Linux: this repository only, limits, and the rules for pushes (D-039).
func (s *server) gitRequest(q *question) error {
	g := q.Git
	if g == nil || g.Service != "git-upload-pack" && g.Service != "git-receive-pack" {
		return &Problem{OutOfOrder, "not a request of Git's"}
	}
	method, path, body, length := http.MethodPost, g.Service, io.Reader(q), int64(-1)
	if g.Refs {
		method, path, body, length = http.MethodGet, "info/refs?service="+g.Service, http.NoBody, 0
	} else {
		// As Git does: a request is sent whole, with its length, unless it
		// is long.
		start, err := io.ReadAll(io.LimitReader(q, wholeRequest))
		if err != nil {
			return err
		}
		if body = bytes.NewReader(start); len(start) == wholeRequest {
			body = io.MultiReader(body, q)
		} else {
			length = int64(len(start))
		}
	}
	r, err := http.NewRequestWithContext(q.ctx, method, "http://courier/"+s.set.Owner+"/"+s.set.Repo+".git/"+path, body)
	if err != nil {
		return err
	}
	r.ContentLength = length
	if !g.Refs {
		r.Header.Set("Content-Type", "application/x-"+g.Service+"-request")
		r.Header.Set("Accept", "application/x-"+g.Service+"-result")
	}
	if g.Protocol != "" {
		r.Header.Set("Git-Protocol", g.Protocol)
	}
	if g.Backup != nil {
		if g.Service != "git-receive-pack" || g.Refs {
			return &Problem{OutOfOrder, "not a push"}
		}
		if s.who.ID <= 0 {
			return &Problem{NoSignIn, "GitHub did not say whose sign-in it is"}
		}
		ref := BackupRef(g.Backup.Session, s.who.ID)
		if _, _, ok := ParseBackupRef(ref); !ok {
			return &Problem{OutOfOrder, "not a session"}
		}
		if err := s.git.AddGrant(broker.Grant{Ref: ref, Old: g.Backup.Old, New: g.Backup.New}); err != nil {
			return err
		}
		defer s.git.ClearGrants()
	}
	s.refused, s.lost, s.ended, s.shut = nil, nil, false, 0
	w := &reply{out: s.out, head: http.Header{}, status: http.StatusOK}
	err = serve(s.git, w, r)
	switch {
	case err != nil:
		return err
	case q.ctx.Err() != nil:
		return context.Cause(q.ctx)
	case s.ended:
		if err := s.wipe(); err != nil {
			return err
		}
		return &Problem{SignedOut, "GitHub no longer accepts the sign-in"}
	case s.refused != nil:
		return &Problem{Refused, s.refused.Error()}
	case w.err != nil:
		return w.err
	case s.lost != nil && w.status == http.StatusOK:
		return &Problem{Offline, "the connection to GitHub broke off: " + logx.Redact(s.lost.Error())}
	case s.lost != nil:
		return &Problem{Offline, "cannot reach GitHub: " + logx.Redact(s.lost.Error())}
	case w.status == http.StatusOK:
		return nil
	}
	kind := Refused
	switch {
	case w.status == http.StatusBadGateway:
		kind = Offline
	case w.status == http.StatusForbidden && s.tok == nil:
		kind = NoSignIn
	case s.shut == http.StatusNotFound:
		kind = Unseen
	case s.shut == http.StatusForbidden && g.Service == "git-receive-pack":
		kind = ReadOnly
	}
	return &Problem{kind, strings.TrimPrefix(strings.TrimSpace(w.text.String()), "gitbox: ")}
}

func serve(h http.Handler, w http.ResponseWriter, r *http.Request) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = errors.New("the request failed inside the courier")
		}
	}()
	h.ServeHTTP(w, r)
	return nil
}

// reply sends what GitHub answers as the body of the answer, and keeps
// what is said instead of one.
type reply struct {
	out    *frames
	head   http.Header
	status int
	text   strings.Builder
	err    error
}

func (w *reply) Header() http.Header { return w.head }
func (w *reply) WriteHeader(n int)   { w.status = n }
func (w *reply) Write(b []byte) (int, error) {
	if w.status != http.StatusOK {
		if w.text.Len() < 4<<10 {
			w.text.Write(b[:min(len(b), 4<<10)])
		}
		return len(b), nil
	}
	n := 0
	for len(b) > 0 && w.err == nil {
		piece := b[:min(len(b), pieceSize)]
		if w.err = w.out.send(frameData, piece); w.err == nil {
			n, b = n+len(piece), b[len(piece):]
		}
	}
	return n, w.err
}

// noteLog sends the courier's log to Gitbox.
type noteLog struct{ out *frames }

func (l noteLog) Write(b []byte) (int, error) {
	return len(b), l.out.json(frameNote, note{Log: strings.TrimSpace(string(b))})
}

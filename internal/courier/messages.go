package courier

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
)

// The operations. There is none that returns the credential.
const (
	opOpen   = "open"    // the first one: which repository, and how to reach GitHub
	opSignIn = "sign-in" // the device flow; its code comes as a note
	opList   = "list"    // the repositories to choose from, before there is one
	opBind   = "bind"    // the repository, if it was not known at first; once
	opGit    = "git"     // one request of Git's to GitHub, for that repository
	opRevoke = "revoke"  // GitHub is asked to revoke the credential, which is then erased
)

// ask is a question.
type ask struct {
	ID   uint64
	Op   string
	Open *Settings   `json:",omitempty"`
	Git  *GitRequest `json:",omitempty"`
	Bind *Binding    `json:",omitempty"`
}

// Settings are what the courier is told once, before anything else.
type Settings struct {
	Version     int
	Owner, Repo string   // the only repository it goes to; "" when it is not chosen yet
	ClientID    string   // of the GitHub app
	Scopes      []string // asked for with an OAuth app
	Proxy       string   // http://host:port, or ""
}

// Binding is the repository that a courier goes to from now on, and never to
// another one.
type Binding struct {
	Owner, Repo string
	// Look has GitHub say first whether it shows that repository to the
	// account. If not, nothing is bound and another one can be tried.
	Look bool
}

// GitRequest is one of the four requests with which Git fetches and
// pushes over HTTP.
type GitRequest struct {
	Service string // git-upload-pack or git-receive-pack
	// Refs asks for the server's list of refs. Without it the question's
	// body is what Git sends to the service.
	Refs     bool
	Protocol string // the Git-Protocol header: "version=2" or ""
	// Backup allows a push to change one branch that pushes may not change
	// otherwise: a backup of the account that is signed in.
	Backup *Backup `json:",omitempty"`
}

// Backup is a change of the branch BackupRef(Session, the signed-in
// account's number). Old and New are commits; New is 40 zeros to delete
// the branch, and Old to create it.
type Backup struct{ Session, Old, New string }

// BackupRef is the branch on GitHub that holds the automatic backup of a
// session (WINDOWS.md §10, S1).
func BackupRef(session string, account int64) string {
	return fmt.Sprintf("refs/heads/gitbox/recovery/%s/auto-%d", session, account)
}

var backupRE = regexp.MustCompile(`^refs/heads/gitbox/recovery/([0-9a-f]{16})/auto-([1-9][0-9]{0,18})$`)

// ParseBackupRef takes a BackupRef apart.
func ParseBackupRef(ref string) (session string, account int64, ok bool) {
	m := backupRE.FindStringSubmatch(ref)
	if m == nil {
		return "", 0, false
	}
	account, err := strconv.ParseInt(m[2], 10, 64)
	return m[1], account, err == nil
}

// note is news before an answer.
type note struct {
	Code *Code  `json:",omitempty"`
	Log  string `json:",omitempty"`
}

// Code is what the user types on GitHub's page.
type Code struct {
	UserCode, Address string
	Expires           time.Time
}

// answer ends a question.
type answer struct {
	ID      uint64
	Problem *Problem    `json:",omitempty"`
	Grant   *auth.Grant `json:",omitempty"`
	Revoked *Revoked    `json:",omitempty"`
	Listed  *Listed     `json:",omitempty"`
}

// Listed is what there is to choose from.
type Listed struct {
	Repos []Repo
	All   bool // the app may open all of the account's own repositories
}

// Repo is one of them: OWNER/REPO, and whether it has no files yet.
type Repo struct {
	Name  string
	Empty bool `json:",omitempty"`
}

// Revoked is what became of the credential at GitHub. The courier's own
// copy is gone in every case.
type Revoked struct {
	Result auth.Revocation
	Why    string // when Result is not auth.RevokeConfirmed
}

// Kinds of problems that Gitbox can say more about.
const (
	Withdrawn  = "withdrawn"    // the question was cancelled
	Denied     = "denied"       // the user refused the sign-in on GitHub
	Expired    = "expired"      // nobody typed the code in time
	NoClient   = "no-client"    // no GitHub app is configured
	NoSignIn   = "no-sign-in"   // it needs the credential, and there is none
	SignedOut  = "signed-out"   // GitHub does not know the credential any more
	Refused    = "refused"      // GitHub, or the rules for pushes, said no
	Unseen     = "unseen"       // GitHub shows this account no such repository
	ReadOnly   = "read-only"    // this account may not push there
	Offline    = "offline"      // GitHub cannot be reached
	OutOfOrder = "out-of-order" // not a question for now, or not one at all
)

// Problem is why a question was not answered.
type Problem struct{ Kind, Text string }

func (p *Problem) Error() string { return p.Text }

// IsProblem is whether err is a problem of this kind.
func IsProblem(err error, kind string) bool {
	var p *Problem
	return errors.As(err, &p) && p.Kind == kind
}

// decode reads exactly one JSON value that has no field it does not know.
func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errFrame
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errFrame
	}
	return nil
}

package recovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitobj"
)

// Uploading a snapshot to a recovery branch (PLAN 12.7, D-052).
//
// The host decides everything: which files go, the commit they make and
// its id, and the branch. A session then runs a fixed program in the
// sandbox (`__recoverpush`) that rebuilds that commit with git in an
// empty repository, checks that git produced the same id, and pushes it
// through the broker, which allows the push only for that branch, only
// as a creation and only for that commit. Nothing from the workspace
// runs, and the user's workspace is not mounted.

// Identity is the author and committer of every recovery commit, so its
// id depends only on the snapshot.
var Identity = struct{ Name, Email string }{"Gitbox recovery", "recovery@gitbox.invalid"}

// ErrSHA256 reports a snapshot of a repository in Git's SHA-256 object
// format, which uploads do not support yet.
var ErrSHA256 = errors.New("the repository uses Git's SHA-256 object format, which recovery uploads do not support yet")

// Left is a file of the snapshot that is not uploaded, and why.
type Left struct {
	Path, Why string
}

// UploadFile is one file of the recovery commit.
type UploadFile struct {
	Entry
	Mode string    // gitobj.ModeFile, ModeExec or ModeSymlink
	ID   gitobj.ID // Git blob id
}

// Upload is a recovery commit, decided on the host.
type Upload struct {
	Repo     string // OWNER/REPO
	Snapshot string
	Ref      string // refs/heads/gitbox/recovery/<session>/<snapshot>
	Base     string // parent commit, "" for a commit with none
	Tree     gitobj.ID
	Commit   gitobj.ID
	Message  string
	When     time.Time
	Files    []UploadFile // sorted by path
	Left     []Left       // sorted by path
}

// Branch is the branch name the user sees.
func (u *Upload) Branch() string { return strings.TrimPrefix(u.Ref, "refs/heads/") }

// RecoveryRef is the branch a snapshot is uploaded to.
func RecoveryRef(session, id string) string {
	return "refs/heads/gitbox/recovery/" + session + "/" + id
}

var recoveryRefRe = regexp.MustCompile(`^refs/heads/gitbox/recovery/[0-9a-f]{16}/[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

// Why a file is left out.
const (
	whySensitive = "sensitive: never uploaded"
	whyName      = "Git does not accept this name in a commit"
	whyControl   = "control character in the name"
)

// gitRefuses reports whether git would refuse p (verify_path with
// core.protectNTFS and core.protectHFS, both on by default), or Gitbox
// keeps it out because it cannot be shown safely. Conservative: a name
// left out here is listed, never silently dropped.
func gitRefuses(p, typ string) string {
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return whyControl
		}
	}
	if strings.ContainsRune(p, '\\') {
		return whyName
	}
	for _, c := range strings.Split(p, "/") {
		l := strings.TrimRight(strings.ToLower(c), ". ")
		// HFS+ ignores some Unicode characters in names; refuse any
		// name with them that could read as .git.
		l = strings.Map(func(r rune) rune {
			if r == 0x200c || r == 0x200d || r == 0x200e || r == 0x200f || (r >= 0x202a && r <= 0x202e) ||
				(r >= 0x206a && r <= 0x206f) || r == 0xfeff {
				return -1
			}
			return r
		}, l)
		if l == ".git" || l == "git~1" || strings.HasPrefix(l, ".git:") {
			return whyName
		}
	}
	if typ == "symlink" {
		switch strings.ToLower(path.Base(p)) {
		case ".gitmodules", ".gitattributes", ".gitignore", ".mailmap":
			return whyName
		}
	}
	return ""
}

// PlanUpload decides the recovery commit for snapshot m of store s. It
// reads and verifies every blob it includes. Sensitive files are always
// left out (addendum 6.6), with names Git refuses and files the snapshot
// itself left out.
func PlanUpload(s *Store, m *Manifest) (*Upload, error) {
	if m.Repo == "" || !strings.Contains(m.Repo, "/") {
		return nil, errors.New("the snapshot is of the default workspace, which has no repository to upload to")
	}
	if len(m.BaseCommit) == 64 {
		return nil, ErrSHA256
	}
	if m.BaseCommit != "" && !gitobj.Valid(m.BaseCommit) {
		return nil, fmt.Errorf("%w: bad base commit", ErrCorrupt)
	}
	u := &Upload{Repo: m.Repo, Snapshot: m.ID, Ref: RecoveryRef(m.Session, m.ID), Base: m.BaseCommit, When: m.Created.UTC().Truncate(time.Second)}
	if !recoveryRefRe.MatchString(u.Ref) {
		return nil, fmt.Errorf("%w: bad snapshot name", ErrCorrupt)
	}
	var tree []gitobj.File
	for _, e := range m.Files {
		why := gitRefuses(e.Path, e.Type)
		if why == "" && e.Sensitive {
			why = whySensitive
		}
		if why != "" {
			u.Left = append(u.Left, Left{e.Path, why})
			continue
		}
		f := UploadFile{Entry: e}
		switch e.Type {
		case "symlink":
			f.Mode, f.ID = gitobj.ModeSymlink, gitobj.Blob([]byte(e.Link))
		case "file":
			data, ok, err := s.ReadBlob(&e, e.Size)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.Path, err)
			}
			if !ok {
				return nil, fmt.Errorf("%w: %s is larger than recorded", ErrCorrupt, e.Path)
			}
			f.Mode, f.ID = gitobj.ModeFile, gitobj.Blob(data)
			if e.Mode&0o100 != 0 {
				f.Mode = gitobj.ModeExec
			}
		default:
			return nil, fmt.Errorf("%w: %s has type %q", ErrCorrupt, e.Path, e.Type)
		}
		u.Files = append(u.Files, f)
		tree = append(tree, gitobj.File{Path: e.Path, Mode: f.Mode, ID: f.ID})
	}
	for _, sk := range m.Skipped {
		u.Left = append(u.Left, Left{sk.Path, "not in the snapshot: " + sk.Reason})
	}
	if len(u.Files) == 0 {
		return nil, errors.New("nothing in the snapshot can be uploaded")
	}
	sort.Slice(u.Files, func(i, j int) bool { return u.Files[i].Path < u.Files[j].Path })
	sort.Slice(u.Left, func(i, j int) bool { return u.Left[i].Path < u.Left[j].Path })
	var err error
	if u.Tree, _, err = gitobj.Tree(tree); err != nil {
		return nil, err
	}
	u.Message = uploadMessage(m, u)
	sig := gitobj.Signature{Name: Identity.Name, Email: Identity.Email, When: u.When}
	var parents []gitobj.ID
	if u.Base != "" {
		parents = []gitobj.ID{gitobj.ID(u.Base)}
	}
	if u.Commit, _, err = gitobj.Commit(u.Tree, parents, sig, sig, u.Message); err != nil {
		return nil, err
	}
	return u, nil
}

// uploadMessage holds only what Gitbox knows to be plain: no file or
// branch names, which come from the sandbox.
func uploadMessage(m *Manifest, u *Upload) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gitbox recovery snapshot %s\n\n", m.ID)
	fmt.Fprintf(&b, "Saved from Gitbox session %s at %s (%s, %s).\n", m.Session, u.When.Format(time.RFC3339), m.Reason, m.Consistency)
	if u.Base != "" {
		fmt.Fprintf(&b, "The session started from commit %s.\n", u.Base)
	} else {
		b.WriteString("The session had no commit to start from, so this commit has no parent.\n")
	}
	fmt.Fprintf(&b, "%d files are included.", len(u.Files))
	if n := len(u.Left); n > 0 {
		fmt.Fprintf(&b, " %d were left out (sensitive files, names Git refuses,\nfiles the snapshot did not save); any of them that the parent\ncommit has appear here as deleted.", n)
	}
	b.WriteString("\n\nThis branch is for review. Gitbox never merges it.\n")
	return b.String()
}

// uploadPlan is the file __recoverpush reads.
type uploadPlan struct {
	Version int            `json:"version"`
	Ref     string         `json:"ref"`
	Base    string         `json:"base,omitempty"`
	Tree    string         `json:"tree"`
	Commit  string         `json:"commit"`
	Message string         `json:"message"`
	Time    int64          `json:"time"`
	Files   []uploadPlanFE `json:"files"`
}

type uploadPlanFE struct {
	Path jsonName `json:"path"`
	Mode string   `json:"mode"`
	ID   string   `json:"id"`
}

// Stage writes the upload into dir, which must not exist: plan.json and
// blobs/<git id>, readable only by this user. The sandbox gets dir,
// read-only, as its /workspace.
func (u *Upload) Stage(s *Store, dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return err
	}
	p := uploadPlan{Version: 1, Ref: u.Ref, Base: u.Base, Tree: string(u.Tree), Commit: string(u.Commit), Message: u.Message, Time: u.When.Unix()}
	for _, f := range u.Files {
		p.Files = append(p.Files, uploadPlanFE{jsonName(f.Path), f.Mode, string(f.ID)})
		var data []byte
		if f.Type == "symlink" {
			data = []byte(f.Link)
		} else {
			e := f.Entry
			b, ok, err := s.ReadBlob(&e, e.Size)
			if err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
			if !ok || gitobj.Blob(b) != f.ID {
				return fmt.Errorf("%w: %s changed since the upload was planned", ErrCorrupt, f.Path)
			}
			data = b
		}
		if err := writeNew(filepath.Join(dir, "blobs", string(f.ID)), data); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeNew(filepath.Join(dir, "plan.json"), b)
}

func writeNew(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

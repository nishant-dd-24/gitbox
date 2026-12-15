// Package gitobj computes Git object ids (SHA-1 object format) on the
// host, without running git: a blob's, a tree's built from a list of
// files, and a commit's. Gitbox uses it to know, before anything runs in
// a sandbox, exactly which commit an upload must produce (PLAN 12.7,
// D-052).
package gitobj

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Modes Git records in a tree.
const (
	ModeFile    = "100644"
	ModeExec    = "100755"
	ModeSymlink = "120000"
	ModeTree    = "40000"
)

// ID is a 40-hex-digit SHA-1 object id.
type ID string

func hash(kind string, body []byte) ID {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, len(body))
	h.Write(body)
	return ID(hex.EncodeToString(h.Sum(nil)))
}

// Blob is the id `git hash-object --no-filters` gives contents.
func Blob(contents []byte) ID { return hash("blob", contents) }

// Valid reports whether s is a SHA-1 object id in lower-case hex.
func Valid(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

// File is one entry of the tree to build: a slash-separated path, its
// mode (ModeFile, ModeExec or ModeSymlink) and its blob id.
type File struct {
	Path string
	Mode string
	ID   ID
}

// Object is one tree object: its id and its encoded body.
type Object struct {
	ID   ID
	Body []byte
}

type dir struct {
	files map[string]File
	dirs  map[string]*dir
}

// Tree returns the id of the root tree holding files, and every tree
// object, root last. Paths must be clean, relative and distinct, and no
// path may also be a directory of another.
func Tree(files []File) (ID, []Object, error) {
	root := &dir{files: map[string]File{}, dirs: map[string]*dir{}}
	for _, f := range files {
		if !Valid(string(f.ID)) {
			return "", nil, fmt.Errorf("%q: bad object id", f.Path)
		}
		switch f.Mode {
		case ModeFile, ModeExec, ModeSymlink:
		default:
			return "", nil, fmt.Errorf("%q: bad mode %q", f.Path, f.Mode)
		}
		parts := strings.Split(f.Path, "/")
		d := root
		for i, name := range parts {
			if name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0) {
				return "", nil, fmt.Errorf("%q: not a clean relative path", f.Path)
			}
			if i == len(parts)-1 {
				if _, ok := d.files[name]; ok {
					return "", nil, fmt.Errorf("%q: listed twice", f.Path)
				}
				if _, ok := d.dirs[name]; ok {
					return "", nil, fmt.Errorf("%q: is also a directory", f.Path)
				}
				d.files[name] = f
				break
			}
			if _, ok := d.files[name]; ok {
				return "", nil, fmt.Errorf("%q: a parent is also a file", f.Path)
			}
			sub, ok := d.dirs[name]
			if !ok {
				sub = &dir{files: map[string]File{}, dirs: map[string]*dir{}}
				d.dirs[name] = sub
			}
			d = sub
		}
	}
	var objs []Object
	id, err := writeTree(root, &objs)
	return id, objs, err
}

func writeTree(d *dir, objs *[]Object) (ID, error) {
	type ent struct {
		key, mode, name string
		id              ID
	}
	var ents []ent
	for name, f := range d.files {
		ents = append(ents, ent{name, f.Mode, name, f.ID})
	}
	for name, sub := range d.dirs {
		id, err := writeTree(sub, objs)
		if err != nil {
			return "", err
		}
		// Git sorts a tree's entries as if a directory's name ended in "/".
		ents = append(ents, ent{name + "/", ModeTree, name, id})
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].key < ents[j].key })
	var body []byte
	for _, e := range ents {
		raw, err := hex.DecodeString(string(e.id))
		if err != nil {
			return "", err
		}
		body = append(body, e.mode...)
		body = append(body, ' ')
		body = append(body, e.name...)
		body = append(body, 0)
		body = append(body, raw...)
	}
	id := hash("tree", body)
	*objs = append(*objs, Object{id, body})
	return id, nil
}

// Signature is an author or committer line: a name, an address and a
// time, always written in UTC (+0000).
type Signature struct {
	Name, Email string
	When        time.Time
}

func (s Signature) line() (string, error) {
	if strings.ContainsAny(s.Name, "<>\n\x00") || strings.ContainsAny(s.Email, "<>\n\x00") || s.Name == "" {
		return "", errors.New("bad name or address for a commit")
	}
	return s.Name + " <" + s.Email + "> " + strconv.FormatInt(s.When.Unix(), 10) + " +0000", nil
}

// Commit is the id and body `git commit-tree` writes for tree, parents,
// author, committer and message, with no extra headers (no signature, no
// encoding). The message must end with a newline.
func Commit(tree ID, parents []ID, author, committer Signature, message string) (ID, []byte, error) {
	if !Valid(string(tree)) {
		return "", nil, errors.New("bad tree id")
	}
	if !strings.HasSuffix(message, "\n") || strings.ContainsRune(message, 0) {
		return "", nil, errors.New("a commit message must end with a newline and hold no NUL")
	}
	var b strings.Builder
	b.WriteString("tree " + string(tree) + "\n")
	for _, p := range parents {
		if !Valid(string(p)) {
			return "", nil, errors.New("bad parent id")
		}
		b.WriteString("parent " + string(p) + "\n")
	}
	a, err := author.line()
	if err != nil {
		return "", nil, err
	}
	c, err := committer.line()
	if err != nil {
		return "", nil, err
	}
	b.WriteString("author " + a + "\ncommitter " + c + "\n\n" + message)
	body := []byte(b.String())
	return hash("commit", body), body, nil
}

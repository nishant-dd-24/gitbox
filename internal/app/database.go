package app

import (
	"context"
	"path"
	"strings"
	"time"
)

// DatabaseLink copies the project's databases (Managed Mode; D-086 u).
// Nil where there is no such thing.
type DatabaseLink struct {
	List func(ctx context.Context) ([]Database, error)
	// Copy makes a copy beside the database, and Make a database from its
	// copy. Both take a Database's Path.
	Copy, Make func(ctx context.Context, path string) error
}

// Database is one that is not in the repository itself.
type Database struct {
	Path   string    // in the project
	Copy   string    // where its copy is, or would be
	Here   bool      // the database is here; else only its copy is
	Copied time.Time // when the copy was made; zero: there is none
}

func (d Database) names() (database, copied string) { return path.Base(d.Path), path.Base(d.Copy) }

// Words say how the database stands.
func (d Database) Words() string {
	name, copied := d.names()
	switch {
	case !d.Here:
		return copied + " is the copy of a database, and " + name + " is not on this PC."
	case d.Copied.IsZero():
		return "The database " + name + " is only on this PC. GitHub gets a copy of it if you have one made."
	}
	return "The database " + name + " is only on this PC. Its copy " + copied + " has it as it was on " + d.Copied.Local().Format("2 Jan, 15:04") + "."
}

// Do is what can be done, in a button's words.
func (d Database) Do() string {
	name, copied := d.names()
	switch {
	case !d.Here:
		return "Make " + name + " from it"
	case d.Copied.IsZero():
		return "Copy it to " + copied
	}
	return "Copy it again"
}

// Did says that it is done.
func (d Database) Did() string {
	name, copied := d.names()
	if !d.Here {
		return name + " is made from " + copied + ", in " + strings.TrimSuffix(path.Dir(d.Path), "/") + "."
	}
	return copied + " has the database as it is now. It is a file like any other: put it in a checkpoint to have it in your history."
}

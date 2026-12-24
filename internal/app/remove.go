package app

import (
	"context"
	"fmt"
	"strings"
)

// RemovalLink takes a finished project off this PC (Managed Mode;
// D-086 t). Nil where there is no such thing.
type RemovalLink struct {
	// Look brings the work to GitHub and says what a removal would take
	// away. Its error is why the project stays.
	Look func(ctx context.Context) (*Removal, error)
	// Remove does it, if all is still as it was for the last Look. The
	// session has only to end then.
	Remove func(ctx context.Context) error
}

// Removal is what would become of a project's files.
type Removal struct {
	Repo, Folder string
	Editor       string
	Branch       string   // the backup that has what is not uploaded; "" if all is uploaded
	Only         []string // files that are nowhere else
	Typed        []string // what was never saved in the editor
	Made         []string // folders that the tools make again
	Copies       int      // recovery copies
}

// RemovalPart is a sentence of a Removal, and what it is about.
type RemovalPart struct {
	Text  string
	Items []string
	Lost  bool // the items would be lost
}

// Parts say what a removal means.
func (r *Removal) Parts() []RemovalPart {
	safe := "GitHub has all your work."
	if r.Branch != "" {
		safe = "GitHub has all your work. What is not uploaded is in a backup, on the branch " + r.Branch + ". Gitbox offers it when you open the project on another PC."
	}
	out := []RemovalPart{{Text: safe}}
	items := func(text string, all []string) {
		const most = 20
		if len(all) == 0 {
			return
		}
		show := all[:min(len(all), most)]
		if n := len(all) - most; n > 0 {
			show = append(show[:most:most], fmt.Sprintf("and %d more", n))
		}
		out = append(out, RemovalPart{Text: text, Items: show, Lost: true})
	}
	items("These files are only on this PC, and would be lost. Copy what you need first:", r.Only)
	items("This was never saved in "+r.Editor+", and would be lost with the recovery copies:", r.Typed)
	goes := "Gitbox would delete the folder " + r.Folder + ", what " + r.Editor + " keeps of it for itself, and "
	switch r.Copies {
	case 0:
		goes += "what it has kept itself."
	case 1:
		goes += "1 recovery copy and the undone work that it has kept."
	default:
		goes += fmt.Sprintf("%d recovery copies and the undone work that it has kept.", r.Copies)
	}
	if len(r.Made) > 0 {
		goes += " That includes " + listed(r.Made) + ", which " + r.Editor + " makes again."
	}
	return append(out, RemovalPart{Text: goes})
}

// Risky is whether something would be lost.
func (r *Removal) Risky() bool { return len(r.Only)+len(r.Typed) > 0 }

// Removed says that it is done.
func (r *Removal) Removed() string {
	w := r.Repo + " is no longer on this PC."
	if r.Branch != "" {
		return w + " GitHub has your work; what was not uploaded is in the backup on " + r.Branch + "."
	}
	return w + " GitHub has all your work."
}

// Text is the parts as lines, for a terminal.
func (r *Removal) Text() string {
	var b strings.Builder
	for _, p := range r.Parts() {
		b.WriteString(p.Text + "\n")
		for _, i := range p.Items {
			b.WriteString("  " + i + "\n")
		}
	}
	return b.String()
}

package cli

import (
	"sort"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// runExplain explains a Git word or a Gitbox operation in plain words,
// with the technical detail after it (PLAN 14.3, D-062). With no word it
// lists what it can explain. It reads no configuration and starts
// nothing.
func runExplain(opts *Options, env Env) int {
	q := strings.ToLower(strings.TrimSpace(opts.Explain))
	if q == "" {
		sayln(env.Stdout, "gitbox explain WORD explains a Git word or a Gitbox operation.")
		sayln(env.Stdout, "\nGit words:")
		terms := make([]string, 0, len(app.Glossary))
		for k := range app.Glossary {
			terms = append(terms, k)
		}
		sort.Strings(terms)
		sayln(env.Stdout, wrap(strings.Join(terms, ", "), "  ", 78))
		sayln(env.Stdout, "\nOperations:")
		for _, o := range app.Operations() {
			sayf(env.Stdout, "  %-16s %s\n", o.ID, o.Name)
		}
		return ExitOK
	}
	found := false
	if g, ok := app.Glossary[q]; ok {
		sayln(env.Stdout, wrap(q+": "+g, "", 78))
		found = true
	}
	ops := app.Palette(q)
	if o, ok := app.Lookup(q); ok {
		ops = []app.Operation{o}
	}
	if len(ops) > 3 {
		ops = ops[:3]
	}
	for _, o := range ops {
		if found {
			sayln(env.Stdout)
		}
		found = true
		sayf(env.Stdout, "%s (%s)\n", o.Name, o.ID)
		sayln(env.Stdout, wrap(o.Explain, "  ", 78))
		sayln(env.Stdout, wrap("Details: "+o.Technical, "  ", 78))
		if o.Command != "" {
			sayf(env.Stdout, "  Like: %s (run by Gitbox in the sandbox)\n", o.Command)
		}
	}
	if !found {
		sayf(env.Stderr, "gitbox: nothing to explain for %q; run 'gitbox explain' for the list\n", opts.Explain)
		return ExitUsage
	}
	return ExitOK
}

// wrap fills text into lines of at most width columns, each starting
// with indent; a word longer than a line stands alone.
func wrap(text, indent string, width int) string {
	var b strings.Builder
	line := indent
	for _, w := range strings.Fields(text) {
		if len(line) > len(indent) && len(line)+1+len(w) > width {
			b.WriteString(line + "\n")
			line = indent
		}
		if len(line) > len(indent) {
			line += " "
		}
		line += w
	}
	b.WriteString(line)
	return b.String()
}

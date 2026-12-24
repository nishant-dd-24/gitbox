package web

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/activity"
	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// gitWords are the words that somebody who has never used Git does not know
// (docs/product-ux/PRODUCT_UX_STRATEGY.md, section 5). testdata/pagecheck.mjs
// looks for the same ones on the page.
var gitWords = regexp.MustCompile(`(?i)\b(git|origin/\S*|HEAD|staged|tracked|untracked|diff|hunks?|revert(ed)?|reset|amend(ed)?|commit(s|ted)?|terminal|snapshots?|sandbox(es)?|repositor(y|ies)|workspaces?|merg(e|es|ed|ing)|conflicts?|branch(es)?|fetch(ed)?|push(ed)?|pull|rebase|abort|recovery strip)\b`)

// notOnThePage are sentences that a student's page cannot show: about what
// only the commands do, or only the other modes.
var notOnThePage = []string{
	"Set them once on this computer", // another mode's way to a name
}

// studentTexts are the sentences of the files that a student's page can show:
// a Problem's, a review's or result's, and what an error says of itself.
func studentTexts(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	var files []string
	for _, p := range []string{"../app/*.go", "../web/*.go", "../managed/*.go"} {
		m, _ := filepath.Glob(p)
		files = append(files, m...)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		switch filepath.Base(name) { // operations that the page does not have
		case "rewrite.go", "replace.go", "kept.go", "branch.go":
			continue
		}
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		add := func(e ast.Expr) {
			ast.Inspect(e, func(n ast.Node) bool {
				if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
					if s, err := strconv.Unquote(l.Value); err == nil && strings.Contains(s, " ") {
						out[s] = fset.Position(l.Pos()).String()
					}
				}
				return true
			})
		}
		field := regexp.MustCompile(`^(What|Safe|Next)$`)
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok && field.MatchString(k.Name) {
					add(n.Value)
				}
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					if s, ok := l.(*ast.SelectorExpr); ok && field.MatchString(s.Sel.Name) {
						add(n.Rhs[min(i, len(n.Rhs)-1)])
					}
				}
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "say" || id.Name == "refuse") && len(n.Args) > 1 {
					for _, a := range n.Args[1:] {
						add(a)
					}
				}
			case *ast.FuncDecl:
				if n.Name.Name == "Plain" || n.Name.Name == "describe" || n.Name.Name == "Sync" || n.Name.Name == "AheadBehind" {
					ast.Inspect(n.Body, func(m ast.Node) bool {
						if r, ok := m.(*ast.ReturnStmt); ok {
							for _, e := range r.Results {
								add(e)
							}
						}
						return true
					})
				}
			case *ast.GenDecl:
				if n.Tok == token.CONST {
					for _, s := range n.Specs {
						if v, ok := s.(*ast.ValueSpec); ok && strings.HasPrefix(v.Names[0].Name, "Explain") {
							for _, e := range v.Values {
								add(e)
							}
						}
					}
				}
			}
			return true
		})
	}
	return out
}

func TestStudentsReadNoGitWords(t *testing.T) {
	texts := studentTexts(t)
	// What internal/cli says of the copies and the history, on Windows.
	for _, s := range []string{"taken when a session started", "taken before a Git operation", "Restored recovery snapshot 20270105-abc into a new folder, C:\\x.",
		"A session that started 2027-01-05 10:00 ended without finishing; it recorded 3 snapshots. Its cleanup did not finish. Gitbox reviews it the next time a full session of this workspace starts, and keeps its work.",
		"Discarded the changes to every tracked file since the last checkpoint.", "Combining work stopped at conflicts in 2 files.",
		"Your work is backed up on GitHub as it is now, in the branch gitbox/recovery/1. It is not uploaded yet"} {
		texts[s] = "internal/cli"
	}
	if len(texts) < 150 {
		t.Fatalf("only %d sentences found; the search is broken", len(texts))
	}
next:
	for s, where := range texts {
		for _, n := range notOnThePage {
			if strings.HasPrefix(s, n) {
				continue next
			}
		}
		got := app.Student(s)
		// What Visual Studio and Windows call it is not Gitbox's to change.
		got = strings.NewReplacer("\"Create Git Repository\"", "", ".git folder", "").Replace(got)
		if gitWords.MatchString(got) {
			t.Errorf("%s: %q in %q", where, gitWords.FindString(got), got)
		}
	}
}

// A file's name is not one of Gitbox's words, whatever it is called.
func TestStudentsKeepTheirNames(t *testing.T) {
	for _, n := range []string{"merge.aspx", "Pages/reset password.aspx", "git notes.txt", "branch-list.css", "snapshot.cs"} {
		if s := n + " has no changes to save."; app.Student(s) != s {
			t.Errorf("%q became %q", s, app.Student(s))
		}
	}
}

// The page at the beginner level of Managed Mode, against the other levels
// and modes, which keep their words.
func TestAPIPlainWords(t *testing.T) {
	managed := func(o *Options) {
		o.Trusted = &uiview.Trusted{Managed: true}
		o.Activity = func(int) ([]activity.Entry, int, error) {
			var es []activity.Entry
			for _, said := range []string{"Combining origin/main stopped at conflicts in 1 file.", "Combined origin/main into this branch.", "Finished after settling conflicts.",
				"Settled 1 file by keeping both.", "Discarded changes since the last checkpoint.", "Went back to before the operation that stopped at conflicts.", "Uploaded main to GitHub."} {
				es = append(es, activity.Entry{Op: "x", Summary: said})
			}
			return es, 0, nil
		}
	}
	all := func(r *apiRig) string {
		var out []string
		for _, c := range []struct {
			method, path string
			body         any
		}{{"GET", "/api/status", nil}, {"GET", "/api/diff", nil}, {"GET", "/api/history", nil}, {"GET", "/api/recovery", nil}, {"GET", "/api/activity", nil},
			{"POST", "/api/recovery/restore", map[string]string{"id": "20270105-abc"}}, {"POST", "/api/end", map[string]any{"confirm": false}}} {
			_, v := r.call(c.method, c.path, c.body)
			delete(v, "undo")
			out = append(out, text(v))
		}
		for _, op := range []string{"save", "upload", "get", "discard"} {
			_, rv := r.call("POST", "/api/plan", map[string]any{"op": op})
			_, res := r.call("POST", "/api/run", map[string]any{"id": rv["id"], "text": "Registration page"})
			delete(rv, "id")
			delete(rv, "command")
			out = append(out, text(rv), text(res))
		}
		return strings.Join(out, "\n")
	}
	r := newAPIRig(t, managed)
	r.ws.hist = &gitop.Log{Commits: []gitop.Commit{{ID: "dddddddddddd", Subject: "Merge remote-tracking branch 'origin/main'", Author: "Asha"}}}
	got := all(r)
	var read func(key string, v any)
	read = func(key string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				read(k, x)
			}
		case []any:
			for _, x := range v {
				read(key, x)
			}
		case string:
			switch key { // what the page does not show
			case "kind", "upstream", "edit", "op", "id":
				return
			}
			if w := gitWords.FindString(v); w != "" {
				t.Errorf("%q in %s: %s", w, key, v)
			}
		}
	}
	for _, l := range strings.Split(got, "\n") {
		var v any
		json.Unmarshal([]byte(l), &v)
		read("", v)
	}
	for _, want := range []string{"Combined two versions", `"line":"3"`, `"state":"changed"`, `"state":"new"`, "look at the copy there", "Uploaded 2 checkpoints"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	for _, mod := range []func(*Options){func(*Options) {}, func(o *Options) { managed(o); o.Level = "advanced" }} {
		if got := all(newAPIRig(t, mod)); !strings.Contains(got, "new, not tracked") || !strings.Contains(got, "diff --git") || !strings.Contains(got, " as 01234567") || !strings.Contains(got, "recovery snapshot") {
			t.Errorf("another reader has other words now: %s", got)
		}
	}
}

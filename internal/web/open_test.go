package web

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// opener stands in for Windows: it notes what would be opened.
type opener struct {
	solutions []string
	showing   string // the solution that the editor has open
	did       []string
	err       error
}

func (o *opener) link(name string) *app.OpenLink {
	return &app.OpenLink{Name: name, Solutions: func() []string { return o.solutions },
		Show: func(s string) bool {
			if o.showing == "" || s != "" && s != o.showing {
				return false
			}
			o.did = append(o.did, "show "+o.showing)
			return true
		},
		Open:   func(s string) error { o.did = append(o.did, "open "+s); return o.err },
		Folder: func() error { o.did = append(o.did, "folder"); return o.err }}
}

func (o *opener) took() string {
	s := strings.Join(o.did, ", ")
	o.did = nil
	return s
}

func TestOpen(t *testing.T) {
	const vs = "Visual Studio"
	two := []string{"CampusEvents.sln", "tools/Import & Export.sln"}
	for _, c := range []struct {
		name string
		o    opener
		vs   string
		in   map[string]any
		code int
		did  string
		said string
	}{
		{"the only solution", opener{solutions: two[:1]}, vs, map[string]any{"what": "editor"}, 200, "open CampusEvents.sln", "Visual Studio is starting"},
		{"several", opener{solutions: two}, vs, map[string]any{"what": "editor"}, 200, "", "[CampusEvents.sln tools/Import & Export.sln]"},
		{"open already", opener{solutions: two, showing: two[1]}, vs, map[string]any{"what": "editor"}, 200, "show " + two[1], "has it open already"},
		{"none", opener{}, vs, map[string]any{"what": "editor"}, 200, "folder", "no solution for Visual Studio"},
		{"the folder", opener{solutions: two}, vs, map[string]any{"what": "folder"}, 200, "folder", "The folder is open"},
		{"without Visual Studio", opener{solutions: two}, "", map[string]any{"what": "folder"}, 200, "folder", "The folder is open"},
		{"it is not here", opener{solutions: two}, "", map[string]any{"what": "editor"}, 404, "", ""},
		{"it does not start", opener{solutions: two[:1], err: errors.New("no room")}, vs, map[string]any{"what": "editor"}, 409, "open CampusEvents.sln", "Visual Studio did not start."},
		{"no folder", opener{err: errors.New("gone")}, vs, map[string]any{"what": "folder"}, 409, "folder", "The folder did not open."},
		// Nothing but the two wishes and a number gets in.
		{"another wish", opener{solutions: two}, vs, map[string]any{"what": "cmd.exe"}, 404, "", ""},
		{"no wish", opener{solutions: two}, vs, map[string]any{}, 404, "", ""},
		{"a path", opener{solutions: two}, vs, map[string]any{"what": "editor", "path": `C:\x.exe`}, 400, "", ""},
		{"a name for a number", opener{solutions: two}, vs, map[string]any{"what": "editor", "choice": two[1]}, 400, "", ""},
		{"a number for a folder", opener{solutions: two}, vs, map[string]any{"what": "folder", "choice": 1}, 404, "", ""},
		{"a choice that nobody offered", opener{solutions: two}, vs, map[string]any{"what": "editor", "choice": 1}, 409, "", "not up to date"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newAPIRig(t, func(o *Options) { o.Open = c.o.link(c.vs) })
			code, out := r.call("POST", "/api/open", c.in)
			if code != c.code || !strings.Contains(fmt.Sprint(out), c.said) {
				t.Errorf("answered %d %v", code, out)
			}
			if got := c.o.took(); got != c.did {
				t.Errorf("did %q, want %q", got, c.did)
			}
		})
	}

	t.Run("choosing", func(t *testing.T) {
		o := &opener{solutions: slices.Clone(two)}
		r := newAPIRig(t, func(op *Options) { op.Open = o.link(vs) })
		ask := func(choice int, want int, did string) {
			t.Helper()
			code, out := r.call("POST", "/api/open", map[string]any{"what": "editor", "choice": choice})
			if got := o.took(); code != want || got != did {
				t.Errorf("choice %d: %d, did %q: %v", choice, code, got, out)
			}
		}
		for _, wrong := range []int{3, -1} {
			ask(0, 200, "")
			ask(wrong, 409, "")
		}
		ask(0, 200, "")
		o.solutions[0], o.solutions[1] = o.solutions[1], o.solutions[0] // the folder changed meanwhile
		ask(2, 200, "open "+two[1])
		ask(2, 409, "") // a list is good for one choice
	})

	t.Run("where nothing can be opened", func(t *testing.T) {
		r := newAPIRig(t, nil)
		if code, _ := r.call("POST", "/api/open", map[string]any{"what": "folder"}); code != 404 {
			t.Errorf("answered %d", code)
		}
		if _, st := r.call("GET", "/api/state", nil); st["opens"] != "" {
			t.Errorf("the page hears %v", st["opens"])
		}
	})
}

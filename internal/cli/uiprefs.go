package cli

import (
	"github.com/nishant-dd-24/gitbox/internal/uistate"
)

// prefsIn keeps the page's choices of who in dir: the level, the theme and
// the hints that did their work (D-087). The choices of nobody, "", last as
// long as the page: on a shared PC the next one is somebody else.
func prefsIn(dir string, who func() string, env Env) (load func() (string, uistate.Prefs, bool), save func(uistate.Prefs) error) {
	load = func() (string, uistate.Prefs, bool) {
		w := who()
		if w == "" {
			return "", uistate.Prefs{}, false
		}
		s, err := uistate.Load(dir)
		if err != nil {
			sayf(env.Stderr, "gitbox: how the page looked last time is not known: %v\n", err)
		}
		p, known := s.Of(w)
		return w, p, known
	}
	save = func(p uistate.Prefs) error {
		w := who()
		if w == "" {
			return nil
		}
		// Read again: another Gitbox may have kept something meanwhile.
		s, err := uistate.Load(dir)
		if err != nil {
			s = &uistate.State{}
		}
		if err := s.Set(w, p); err != nil {
			return err
		}
		return uistate.Save(dir, s)
	}
	return load, save
}

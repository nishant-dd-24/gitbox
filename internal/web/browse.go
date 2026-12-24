package web

import (
	"net/http"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// Signing in on this PC, for somebody whose own it is (S-11): Gitbox opens
// GitHub's page for the code in the browser. The address is in the program;
// the page sends none, and one that it sends is refused.

// SignInPage is GitHub's page for the code.
const SignInPage = "https://github.com/login/device"

// browse answers with open, while code waits.
func browse(w http.ResponseWriter, r *http.Request, open func() error, code *SignInCode) {
	var in struct{}
	if !decode(w, r, &in) {
		return
	}
	// GitHub's page takes the code that GitHub gave for it.
	if open == nil || code == nil || strings.TrimPrefix(code.URI, "https://") != strings.TrimPrefix(SignInPage, "https://") {
		refuse(w, http.StatusConflict, "No code is waiting to be typed.", "Get a new code first.")
		return
	}
	if err := open(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"problem": problemJSON{What: "Your browser did not open.", Details: err.Error(),
			Next: "Open github.com/login/device in it yourself, or use your phone.", Kind: app.ProblemInput}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (a *API) browse(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	c := a.signIn
	a.mu.Unlock()
	browse(w, r, a.o.Browse, c)
}

func (h *Home) browse(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	c := h.signIn
	h.mu.Unlock()
	browse(w, r, h.o.Browse, c)
}

package managed

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/fsafe"
	"github.com/nishant-dd-24/gitbox/internal/recovery"
)

// Where a project stands that nobody has open: the next one at a shared
// PC may be another student (WINDOWS.md §10, S5).

// OnGitHub is what GitHub was last known to have: everything as it was at
// Time, in a backup on Branch or, with Branch "", without one.
type OnGitHub struct {
	Time    time.Time `json:"time"`
	Account string    `json:"account"`
	Branch  string    `json:"branch,omitempty"`
}

const onGitHubFile = "github.json"

// noteOnGitHub remembers g for whoever comes next. Without it they are
// told less.
func (p *Project) noteOnGitHub(g OnGitHub) {
	if b, err := json.Marshal(g); err == nil {
		p.replace(onGitHubFile, b)
	}
}

// LastOnGitHub is what noteOnGitHub remembered, or nil.
func (p *Project) LastOnGitHub() *OnGitHub {
	f, err := fsafe.OpenFile(filepath.Join(p.dir, onGitHubFile), os.O_RDONLY, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	var g OnGitHub
	if json.NewDecoder(io.LimitReader(f, maxRecord)).Decode(&g) != nil || g.Time.IsZero() {
		return nil
	}
	return &g
}

// Standing is what is known of a project without opening it.
type Standing struct {
	Open     bool      // in a Gitbox window
	Used     time.Time // when a session last copied its files; zero: not known
	CutOff   bool      // the last session did not finish
	OnlyHere string    // what is not uploaded, in words; "" for nothing
	GitHub   *OnGitHub // nil: nothing is known
	Typing   *Typing   // what was never saved in the editor
}

// Standing looks at the project, and at nothing on GitHub. It changes
// nothing.
func (p *Project) Standing(ctx context.Context) (*Standing, error) {
	s := &Standing{GitHub: p.LastOnGitHub()}
	lock, _, err := p.Lock()
	switch {
	case errors.Is(err, ErrInUse):
		s.Open = true
		return s, nil
	case err != nil:
		return nil, err
	}
	defer lock.Release()
	if st, err := recovery.Open(p.dir, StoreKey); err == nil {
		if all, err := st.List(); err == nil {
			for _, i := range all {
				if i.Manifest != nil {
					s.Used = i.Manifest.Created
				}
			}
		}
		if left, _, err := p.typings(st, ""); err == nil && len(left) > 0 {
			s.Typing = &left[0]
		}
	}
	cut, err := p.Interrupted()
	if err != nil {
		return nil, err
	}
	s.CutOff = len(cut) > 0
	if err := p.CheckFolder(); err != nil {
		return s, err
	}
	if p.git == "" {
		if p.git, err = FindGit(); err != nil {
			return s, err
		}
	}
	s.OnlyHere, err = p.OnlyHere(ctx)
	return s, err
}

// Recovery copies older than keepCopies go at the end of a session, but
// never the newest keepNewest.
const keepCopies = 30 * 24 * time.Hour

var keepNewest = 50

// prune removes old recovery copies. The session is over, so nobody makes
// one meanwhile. What cannot be removed stays.
func (c *Copies) prune(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.Store.List()
	if err != nil {
		return
	}
	gone := 0
	for i, in := range all {
		old := in.Manifest != nil && in.Manifest.Created.Before(now.Add(-keepCopies)) && i < len(all)-keepNewest
		// One whose writing was cut off, by a crash or a power cut.
		if old || in.Status == recovery.StatusIncomplete {
			if c.Store.Discard(in.Session, in.ID) == nil {
				gone++
			}
		}
	}
	if gone > 0 {
		c.Store.GC()
	}
}

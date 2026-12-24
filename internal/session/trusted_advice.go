//go:build !windows

package session

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nishant-dd-24/gitbox/internal/runtimedir"
	"github.com/nishant-dd-24/gitbox/internal/textsafe"
	"github.com/nishant-dd-24/gitbox/internal/trusted"
)

// TrustedAdvice says, for a Trusted Mode session found stale, where its
// repository stands (PLAN 18.10). The sweep removed the session's
// transfer area and nothing else: the repository is as Git left it when
// the session stopped, so Git's lock files and any unfinished operation
// are named, with where the snapshots taken before each change are
// listed. Gitbox never removes Git's lock files (D-074). Empty for any
// other session.
func TrustedAdvice(st runtimedir.Stale) string {
	if st.Meta == nil || st.Meta.ModeName() != runtimedir.ModeTrusted || st.Meta.Repo == "" {
		return ""
	}
	repo := st.Meta.Repo
	shown := textsafe.Line(repo, 300)
	var b strings.Builder
	fmt.Fprintf(&b, "Trusted Mode session %s on %s ended without finishing (%s). Gitbox removed its transfer area and changed nothing in the repository.", st.ID, shown, textsafe.Line(st.Reason, 0))
	gitDir := filepath.Join(repo, ".git")
	locks, lerr := trusted.GitLocks(gitDir)
	ops, oerr := trusted.InProgress(gitDir)
	switch {
	case lerr != nil || oerr != nil:
		b.WriteString(" Gitbox could not look at its Git directory, so check it yourself.")
	default:
		if len(locks) > 0 {
			fmt.Fprintf(&b, " Git's lock file %s is still there; Gitbox does not remove it. When no other program is using Git in that repository, you can delete it.", textsafe.Line(strings.Join(locks, ", "), 300))
		}
		if len(ops) > 0 {
			fmt.Fprintf(&b, " Git says %s is unfinished there.", strings.Join(ops, " and "))
		}
	}
	fmt.Fprintf(&b, " To see the snapshots taken before each change, run: gitbox recover list --mode trusted %s", shown)
	return b.String()
}

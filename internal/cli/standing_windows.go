package cli

import (
	"context"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/managed"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// standing says whose work a project is, and whether it is only on this
// PC. Whoever sits here next may be somebody else (WINDOWS.md §10, S5).
func standing(p *managed.Project) []string {
	st, err := p.Standing(context.Background())
	if err != nil {
		return []string{"Gitbox could not look at it: " + err.Error()}
	}
	return standingWords(p, st, time.Now())
}

func standingWords(p *managed.Project, st *managed.Standing, now time.Time) []string {
	if st.Open {
		return []string{"It is open already, in another window."}
	}
	var out []string
	if !st.Used.IsZero() {
		used := "Last used " + uiview.Clock(now, st.Used)
		if p.Account != nil {
			used += " by " + p.Account.Login
		}
		if st.CutOff {
			used += ", and cut off without finishing"
		}
		out = append(out, used+".")
	}
	only := strings.TrimSuffix(st.OnlyHere, " not uploaded") // it is said once
	switch g := st.GitHub; {
	case st.OnlyHere == "":
		out = append(out, "GitHub has all of it.")
	case g == nil:
		out = append(out, "Only on this PC: "+only+". There is no backup on GitHub.")
	case g.Branch != "":
		out = append(out, "Not uploaded: "+only+". GitHub has a backup from "+uiview.Clock(now, g.Time)+".")
	default:
		out = append(out, "Only on this PC: "+only+". GitHub had everything "+uiview.Clock(now, g.Time)+".")
	}
	if t := st.Typing; t != nil {
		out = append(out, app.EarlierBackup{Time: t.Time, Unsaved: t.Files, Local: true}.Words(visualStudioName)+" Gitbox offers it when the project is opened.")
	}
	return out
}

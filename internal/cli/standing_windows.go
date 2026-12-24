package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/managed"
)

// standing says whose work a project is, and whether it is only on this
// PC. Whoever sits here next may be somebody else (WINDOWS.md §10, S5).
func standing(p *managed.Project) []string {
	st, err := p.Standing(context.Background())
	if err != nil {
		return []string{"Gitbox could not look at it: " + err.Error()}
	}
	if st.Open {
		return []string{"It is open in a Gitbox window."}
	}
	const day = "2 Jan 2006, 15:04"
	var out []string
	used := ""
	if !st.Used.IsZero() {
		used = "Last used on " + st.Used.Local().Format(day)
		if p.Account != nil {
			used += " by " + p.Account.Login
		}
		if st.CutOff {
			used += ", and cut off without finishing"
		}
		out = append(out, used+".")
	}
	switch g := st.GitHub; {
	case st.OnlyHere == "":
		out = append(out, "GitHub has all of it.")
	case g == nil:
		out = append(out, "Not uploaded: "+st.OnlyHere+". There is no backup on GitHub.")
	case g.Branch != "":
		out = append(out, "Not uploaded: "+st.OnlyHere+". GitHub has a backup from "+g.Time.Local().Format(day)+".")
	default:
		out = append(out, "Not uploaded: "+st.OnlyHere+". GitHub had everything on "+g.Time.Local().Format(day)+".")
	}
	if t := st.Typing; t != nil {
		out = append(out, app.EarlierBackup{Time: t.Time, Unsaved: t.Files, Local: true}.Words(visualStudioName)+" Gitbox offers it when the project is opened.")
	}
	return out
}

package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// BackupLink is the automatic backup to GitHub (Managed Mode; D-086 r) as
// the interfaces show and use it. Nil where there is none.
type BackupLink struct {
	// State asks nobody: it is quick.
	State func() BackupState
	// SignIn has the user sign in to GitHub, which starts the backups, and
	// Later ends a sign-in that waits: they do not want to now.
	SignIn func(ctx context.Context) error
	Later  func()
	// SignOut makes a last backup and signs out of GitHub.
	SignOut func(ctx context.Context) error
	// Look asks GitHub for earlier backups at once.
	Look func(ctx context.Context) error
	// BringBack puts the project in the state of an earlier backup, and
	// Delete deletes one on GitHub; each by its ID.
	BringBack func(ctx context.Context, id string) (*gitop.Moved, error)
	Delete    func(ctx context.Context, id string) error
}

// With a backup, whoever can see the project on GitHub can see work that is
// not uploaded. Nothing may say then that it is only on this PC, so these
// have other words where there is a backup (b is not nil).

// Explain is the function Explain.
func (b *BackupLink) Explain(id string, explanations bool) string {
	s := Explain(id, explanations)
	if b != nil && s != "" {
		switch id {
		case "save":
			return "A checkpoint saves the chosen files as they are now, so you can always come back to this version. " + b.NotUploaded()
		case "upload":
			return "Uploading sends your saved checkpoints on this branch to GitHub, for others to work with. Changes in no checkpoint are not part of that."
		}
	}
	return s
}

// NotUploaded is said of a new checkpoint.
func (b *BackupLink) NotUploaded() string {
	if b != nil {
		return "Upload it when it is ready for others."
	}
	return "It is on this computer only until you upload it."
}

// LeftOut is said of files, such as "2 changed files", that are in no
// checkpoint and so in no upload.
func (b *BackupLink) LeftOut(files string) string {
	if b != nil {
		return files + " not in a checkpoint will not be part of it."
	}
	return files + " not in a checkpoint will stay on this computer."
}

// Brought says that the backup is back, for every interface alike.
func Brought(m *gitop.Moved) string {
	return "The work is back, on " + m.Branch + ". What was in no checkpoint is among your changes."
}

// ExplainDeleteBackup is what deleting an earlier backup means.
const ExplainDeleteBackup = "It is deleted on GitHub and cannot be brought back."

// BackupState is where the backup stands.
type BackupState struct {
	Repo    string
	Editor  string // whose unsaved typing is in it
	CanSign bool   // this PC is set up to sign in to GitHub
	Account string // who is signed in; "" is nobody
	// Time is when GitHub had all the work last, in a backup on Branch or,
	// with All, without one. Zero: not since this session began.
	Time    time.Time
	All     bool
	Branch  string
	Unsaved []string // files of which it has what is not saved
	Left    []string // what stays here, and why
	Trouble string   // why the last try did not work
	// Before is when GitHub had all the work in an earlier session, as far
	// as this PC knows. Zero: not known.
	Before time.Time
	// Why is how Gitbox came to sign out, a sentence; "" if it did not.
	Why     string
	Earlier []EarlierBackup
	// Checked is when Gitbox last looked by itself what others uploaded, and
	// News how often there was something: the status is another one then.
	Checked time.Time
	News    int
}

// EarlierBackup is a backup of the same user's that is not in the project.
type EarlierBackup struct {
	ID      string
	Commit  string
	Time    time.Time
	Branch  string
	Unsaved []string
	Left    int
	Here    bool // made in this folder, by a session that was cut off
	// Local: it is no backup but typing that was never saved, in the last
	// recovery copy of an earlier session on this PC.
	Local bool
}

// Drop says what declining e means, and what is so afterwards.
func (e EarlierBackup) Drop() (explain, done string) {
	if e.Local {
		return "The files stay as they were saved, and Gitbox does not offer the text again. The recovery copy that has it stays for 30 days.",
			"The files stay as they were saved. The text is still in the recovery copy from " + e.Time.Local().Format(backupDay) + "."
	}
	return ExplainDeleteBackup, "The backup is deleted on GitHub."
}

// With is the earlier backup id, or nil.
func (s BackupState) With(id string) *EarlierBackup {
	for i := range s.Earlier {
		if s.Earlier[i].ID == id {
			return &s.Earlier[i]
		}
	}
	return nil
}

// ExplainBackup is what everybody is told before the first backup.
func ExplainBackup(repo, editor string) string {
	return "While you are signed in, Gitbox backs up your work to GitHub every few minutes, with what is not saved in " + editor +
		", so that it is not lost with this PC. The backup is on a branch of its own. Everyone who can see " + repo +
		" on GitHub can see it, half-finished work included. Gitbox deletes it once all your work is uploaded."
}

const (
	backupClock = "15:04"
	backupDay   = "2 Jan 2006, 15:04"
)

// Safe is whether GitHub has the work as it was a few minutes ago.
func (s BackupState) Safe() bool {
	return s.Account != "" && s.Trouble == "" && !s.Time.IsZero()
}

// Had says what GitHub had before this session, without a full stop. On a
// shared PC that may be another student's work.
func (s BackupState) Had() string {
	return "GitHub had the work in this folder as it was on " + s.Before.Local().Format(backupDay) + "; what came later is only on this PC"
}

// Words say in plain language where the backup stands, a sentence each.
func (s BackupState) Words() []string {
	at := s.Time.Local().Format(backupClock)
	var w []string
	switch before := s.Time.IsZero() && !s.Before.IsZero(); {
	case before && s.Account == "" && !s.CanSign:
		w = append(w, "Gitbox is not set up here to sign in to GitHub, so it makes no backup there. "+s.Had()+".")
	case before && s.Account == "" && s.Why != "":
		w = append(w, s.Why+" "+s.Had()+".")
	case before && s.Account == "":
		w = append(w, "Nobody is signed in to GitHub, so there is no new backup. "+s.Had()+".")
	case before && s.Trouble != "":
		w = append(w, "There is no new backup of your work on GitHub yet: "+sentence(s.Trouble), s.Had()+".", "Gitbox tries again every few minutes.")
	case s.Account == "" && !s.CanSign:
		w = append(w, "Gitbox is not set up here to sign in to GitHub, so what you do here is only on this PC.")
	case s.Account == "" && s.Why != "" && s.Time.IsZero():
		w = append(w, s.Why+" What you do here is only on this PC.")
	case s.Account == "" && s.Why != "":
		w = append(w, s.Why+" GitHub has your work as it was at "+at+"; what came later is only on this PC.")
	case s.Account == "" && s.Time.IsZero():
		w = append(w, "Nobody is signed in to GitHub, so nothing is backed up: what you do here is only on this PC.")
	case s.Account == "":
		w = append(w, "Nobody is signed in to GitHub any more. It has your work as it was at "+at+"; what came later is only on this PC.")
	case s.Trouble != "" && s.Time.IsZero():
		w = append(w, "There is no backup of your work on GitHub yet: "+sentence(s.Trouble), "Gitbox tries again every few minutes.")
	case s.Trouble != "":
		w = append(w, "GitHub has your work as it was at "+at+". The backup after that did not work: "+sentence(s.Trouble), "Gitbox tries again every few minutes.")
	case s.Time.IsZero():
		w = append(w, "Gitbox is backing up your work to GitHub.")
	case s.All:
		w = append(w, "Everything you had at "+at+" is on GitHub.")
	default:
		with := ""
		if len(s.Unsaved) > 0 {
			with = ", with what is not saved in " + s.Editor + " (" + listed(s.Unsaved) + ")"
		}
		w = append(w, "Backed up to GitHub at "+at+with+".")
	}
	if len(s.Left) > 0 && s.Account != "" {
		rest := ""
		if n := len(s.Left) - 3; n > 0 {
			rest = fmt.Sprintf("; and %d more", n)
		}
		w = append(w, "Only on this PC: "+strings.Join(s.Left[:min(len(s.Left), 3)], "; ")+rest+".")
	}
	return w
}

// AfterStop says what GitHub has once Gitbox no longer runs: the page shows
// it when Gitbox does not answer any more, and cannot ask then.
func (s BackupState) AfterStop() string {
	switch {
	case !s.Time.IsZero():
		return "The last backup to GitHub was at " + s.Time.Local().Format(backupClock) + ". What you did after that is only on this PC."
	case !s.Before.IsZero():
		return "The last backup to GitHub was on " + s.Before.Local().Format(backupDay) + ". What you did after that is only on this PC."
	}
	return "Nothing was backed up to GitHub in this session, so your work is only on this PC."
}

// Words describe an earlier backup.
func (e EarlierBackup) Words(editor string) string {
	when := e.Time.Local().Format(backupDay)
	if e.Local {
		return "When Gitbox ended here on " + when + ", " + listed(e.Unsaved) + " had typing that was not saved in " + editor + ". It is not in the file now, but a recovery copy on this PC has it."
	}
	if e.Here {
		return "Gitbox was cut off here after " + when + ", while " + listed(e.Unsaved) + " had typing that was not saved in " + editor + ". The backup on GitHub has it."
	}
	w := "GitHub has a backup of your work from " + when + " that is not in this folder. It was made on another PC, or in another folder"
	if e.Branch != "" {
		w += ", on " + e.Branch
	}
	if len(e.Unsaved) > 0 {
		w += ", and has what was not saved in " + editor + " (" + listed(e.Unsaved) + ")"
	}
	return w + "."
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s[len(s)-1:], ".!?") {
		return s
	}
	return s + "."
}

func listed(names []string) string {
	const most = 3
	return strings.Join(names[:min(len(names), most)], ", ") + more(len(names)-most)
}

func more(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(" and %d more", n)
}

// ExplainBringBack says what bringing a backup back does.
const ExplainBringBack = "Bringing a backup back gives you the work areas and files as they were then. What was in no checkpoint is in none again. The project must have no changes of its own; a recovery copy comes first."

// PutBack has put write typing into the files that was never saved there,
// unless the editor has something unsaved now.
func (a *App) PutBack(ctx context.Context, put func(context.Context) error) (*gitop.Moved, error) {
	req := gitop.Request{Op: gitop.OpBringBack}
	if err := a.editorReady(ctx, req); err != nil {
		return nil, err
	}
	if err := put(ctx); err != nil {
		return nil, InWords(err)
	}
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	return &gitop.Moved{Branch: st.Branch}, nil
}

// BringBack puts the project in the state that a backup was made from.
// The interfaces call it through BackupLink.
func (a *App) BringBack(ctx context.Context, e EarlierBackup) (*gitop.Moved, error) {
	r, err := a.call(ctx, gitop.Request{Op: gitop.OpBringBack, Rev: e.Commit}, true)
	if err != nil {
		return nil, err
	}
	return r.Moved, nil
}

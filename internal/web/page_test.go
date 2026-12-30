package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/app"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
	"github.com/nishant-dd-24/gitbox/internal/uistate"
	"github.com/nishant-dd-24/gitbox/internal/uiview"
)

// The page itself (PLAN 16.3): testdata/pagecheck.mjs runs the scripts in a
// small stand-in for a browser's DOM, against this package's real
// server and API, and checks what each view draws. It needs Node; with
// none on the PATH the test is skipped and says so. It is not a
// browser: layout, fonts, colours and focus rings are checked by eye
// only (16.4).
func TestPageDrawsEveryView(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on the PATH; the page's views are not checked here")
	}
	long := strings.Repeat("deeply/nested/", 8) + "file-with-a-long-name.go"
	var kept uistate.Prefs
	toOpen := &opener{solutions: []string{"CampusEvents.sln", "tools/Import & Export.sln"}}
	late := &lateRequest{came: make(chan struct{})}
	cases := []struct {
		name  string
		mod   func(*Options)
		ws    func(*fakeWS)
		after func(*testing.T, *apiRig)
		hold  func(*Server) http.Handler // in front of the server
	}{
		{name: "workbench", after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 1 || r.ws.saved[0] != "Second try" {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
			if len(r.ws.discard) != 0 {
				t.Errorf("going back from the undo review undid %v", r.ws.discard)
			}
			if len(r.rec.restored) != 1 || len(r.rec.discarded) != 0 {
				t.Errorf("snapshots restored %v, discarded %v", r.rec.restored, r.rec.discarded)
			}
			select {
			case <-r.ended:
			default:
				t.Error("ending from the page did not end the interface")
			}
		}},
		{name: "blocked", mod: func(o *Options) {
			o.App, o.Contract, o.LevelChosen = nil, nil, false
			o.Blocked = []string{"bwrap is missing. Install it, then start Gitbox again."}
		}},
		{name: "choose", mod: func(o *Options) { o.LevelChosen = false }},
		{name: "extremes", ws: func(ws *fakeWS) {
			ws.st.Merging = "abc"
			ws.st.Files = nil
			for i := 0; i < 148; i++ {
				ws.st.Files = append(ws.st.Files, gitop.File{Path: fmt.Sprintf("pkg%d/file%d.go", i%7, i), Kind: gitop.KindChanged, Index: ".", Worktree: "M"})
			}
			ws.st.Files = append(ws.st.Files,
				gitop.File{Path: long, Kind: gitop.KindChanged, Index: ".", Worktree: "M"},
				gitop.File{Path: "both.go", Kind: gitop.KindConflict, Index: "U", Worktree: "U"})
			ws.hist = &gitop.Log{Commits: []gitop.Commit{{ID: "eeeeeeeeeeee", Subject: strings.Repeat("x", 500), Author: "B", When: 1767600000}}}
		}},
		{name: "clean", ws: func(ws *fakeWS) { ws.st.Files = nil }},
		// GitHub has no copy of the branch: nothing is up to date.
		{name: "branch", ws: func(ws *fakeWS) { ws.st = gitop.Status{Branch: "contact-form", Head: "abc"} }},
		{name: "trusted", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: "/home/ada/proj", Facts: []string{"First fact.", "Second fact.", "Third fact."}}
			o.EditCommand = ""
		}},
		{name: "managed", mod: func(o *Options) {
			o.LevelChosen = false
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact.", "Second fact.", "Third fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
		}},
		// What Visual Studio has not saved is said beside the files and in
		// the review, and one press saves it.
		{name: "unsaved", mod: func(o *Options) {
			o.Editor = o.App.(*fakeWS).editor()
		}, ws: func(ws *fakeWS) {
			ws.unsaved = app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "Default.aspx.cs"}, {Path: "plain.css", Why: "it is read-only"}}}
		}},
		// The answer about the editor overtakes an older one about the project.
		{name: "overtaken", mod: func(o *Options) {
			o.Editor = o.App.(*fakeWS).editor()
		}, ws: func(ws *fakeWS) {
			ws.unsaved = app.EditorState{Name: "Visual Studio", Unsaved: []app.UnsavedFile{{Path: "Default.aspx.cs"}}}
		}},
		// Both sides have new checkpoints: from the refusal to both kept.
		{name: "combine", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Editor = o.App.(*fakeWS).editor()
		}, ws: func(ws *fakeWS) {
			ws.st.Files, ws.st.Ahead, ws.st.Behind, ws.st.Upstream = nil, 1, 0, "origin/main"
			ws.getErr = &app.Problem{Kind: app.ProblemDiverged, What: "Both you and GitHub have new checkpoints on main.", Safe: "Nothing was changed.", Next: "Combine the two first."}
		}, after: func(t *testing.T, r *apiRig) {
			if got := strings.Join(r.ws.took, " "); got != "abort StudentWeb/StudentWeb.csproj:both StudentWeb/StudentWeb.csproj:both StudentWeb/Site.css:theirs logo.png:ours Old.aspx:theirs finish" {
				t.Errorf("the page asked for %q", got)
			}
		}},
		// The backup: where it stands, the sign-in that starts it, an
		// earlier one to bring back and one to delete, and the last words.
		{name: "backup", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact.", "Second fact.", "Third fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Now = func() time.Time { return time.Date(2026, 12, 25, 14, 0, 0, 0, time.Local) }
			o.Backup = backupLink(o.App.(*fakeWS))
			o.Last = func(context.Context) ([]string, bool) {
				return []string{"NOT on GitHub: 2 files with changes in no checkpoint. It is only on this PC, in C:\\x.", "The backup did not work: Gitbox cannot reach GitHub.", "You are signed out."}, false
			}
		}, ws: func(ws *fakeWS) { ws.st.Files = nil }, after: func(t *testing.T, r *apiRig) {
			if got := strings.Join(r.ws.backup.calls, " "); got != "later signin later signin bring:one bring:one delete:two signout" {
				t.Errorf("the page asked for %q", got)
			}
		}},
		// Typing that was never saved, in copies on this PC: nobody has to
		// be signed in for it.
		{name: "typing", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.App.(*fakeWS).st.Files = nil
			o.Backup = backupLink(o.App.(*fakeWS))
			at := time.Date(2026, 12, 23, 9, 5, 0, 0, time.Local)
			left := []app.EarlierBackup{{ID: "new", Time: at, Local: true, Unsaved: []string{"Default.aspx.cs", "Site.css"}}, {ID: "old", Time: at.Add(-time.Hour), Local: true, Unsaved: []string{"Site.css"}}}
			o.Backup.State = func() app.BackupState {
				return app.BackupState{Repo: "octo/web", Editor: "Visual Studio", Earlier: left}
			}
			o.Backup.BringBack = func(context.Context, string) (*gitop.Moved, error) {
				left = left[1:]
				return &gitop.Moved{Branch: "main"}, nil
			}
			o.Backup.Delete = func(context.Context, string) error { left = left[1:]; return nil }
		}},
		// A checkpoint that needs a sign-in for the name: after it, the
		// checkpoint is saved without another press (UX-13) ...
		{name: "connect", mod: connects, ws: func(ws *fakeWS) { ws.saveBut = []error{noName, noName} }, after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 1 || r.ws.saved[0] != "Registration page, with a photo" {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
		}},
		// ... but not when something has changed since the review.
		{name: "connectChanged", mod: connects, ws: func(ws *fakeWS) {
			ws.saveBut = []error{noName, &app.Problem{Kind: app.ProblemChanged, What: "The project changed after the review."}}
		}, after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 0 {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
		}},
		{name: "leave", mod: func(o *Options) {
			connects(o)
			o.Before = func(context.Context) Ending {
				if o.Backup.State().Account != "" {
					return Ending{Safe: true, Words: []string{"GitHub has all your work."}, Title: "GitHub has your work, but not every file"}
				}
				return Ending{Title: "Your work is only on this PC", Words: []string{"NOT on GitHub: 3 files."}, Connect: true}
			}
			o.Last = func(context.Context) ([]string, bool) { return []string{"GitHub has all your work."}, true }
		}},
		// Everything is on GitHub, so it ends without a question, while other
		// requests are refused because the sign-in is gone already.
		{name: "endsLate", hold: late.hold, mod: func(o *Options) {
			ends(o)
			before, last := o.Before, o.Last
			o.Before = func(ctx context.Context) Ending { late.leaving.Store(true); return before(ctx) }
			o.Last = func(ctx context.Context) ([]string, bool) {
				select { // the session ends once the request is on its way
				case <-late.came:
				case <-time.After(5 * time.Second):
				}
				return last(ctx)
			}
		}, after: func(t *testing.T, r *apiRig) {
			if !late.refused.Load() {
				t.Error("no request was refused while the session ended, so this shows nothing")
			}
		}},
		{name: "endsBroken", mod: ends},
		{name: "endsSignedOut", mod: ends},
		// Gitbox stops, or only seems to.
		{name: "lost", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Backup = backupLink(o.App.(*fakeWS))
			o.Backup.State = func() app.BackupState {
				return app.BackupState{Repo: "octo/web", Editor: "Visual Studio", CanSign: true, Account: "ada", Time: time.Date(2026, 12, 23, 9, 5, 0, 0, time.Local)}
			}
		}},
		{name: "remove", mod: func(o *Options) {
			o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact."}, Managed: true}
			o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
			o.Backup = backupLink(o.App.(*fakeWS))
			copied, tries := false, 0
			o.Databases = &app.DatabaseLink{
				List: func(context.Context) ([]app.Database, error) {
					d := app.Database{Path: "App_Data/School.mdf", Copy: "App_Data/School.bak", Here: true}
					if copied {
						d.Copied = time.Date(2026, 12, 24, 14, 5, 0, 0, time.Local)
					}
					return []app.Database{d, {Path: "App_Data/Old.mdf", Copy: "App_Data/Old.bak"}}, nil
				},
				Copy: func(context.Context, string) error {
					if tries++; tries == 1 {
						return &app.Problem{What: "There is no new copy of App_Data/School.mdf.", Safe: "The database is as it was.", Next: "Try again."}
					}
					copied = true
					return nil
				},
				Make: func(context.Context, string) error { return nil },
			}
			looks, removes := 0, 0
			o.Removal = &app.RemovalLink{
				Look: func(context.Context) (*app.Removal, error) {
					if looks++; looks == 1 {
						return nil, &app.Problem{What: "Visual Studio has changes that are not saved, in Site.css.", Safe: "Nothing was removed.", Next: "Save them, then try again."}
					}
					rm := &app.Removal{Repo: "octo/web", Folder: `C:\Users\ada\source\repos\WebShop`, Editor: "Visual Studio", Copies: 3, Made: []string{".vs", "Web/bin"}, Branch: "gitbox/recovery/00/auto-7"}
					if looks == 2 {
						rm.Only = []string{"App_Data/Shop.mdf (3.0 MB)"}
					}
					return rm, nil
				},
				Remove: func(context.Context) error {
					if removes++; removes == 1 {
						return &app.Problem{What: "A program still has the project open.", Safe: "Nothing was removed.", Next: "Close Visual Studio, then try again."}
					}
					return nil
				},
			}
			o.Last = func(context.Context) ([]string, bool) {
				if removes != 2 {
					return []string{"It was not removed."}, false
				}
				return []string{"octo/web is no longer on this PC. GitHub has all your work."}, true
			}
		}},
		// A review and a checkpoint fail in the API's words, not with a
		// bare status number (F-17).
		{name: "refused", ws: func(ws *fakeWS) {
			ws.planErr = func(paths []string) error {
				if len(paths) < 2 {
					return nil
				}
				return &app.Problem{What: "A file has a control character in its name.", Safe: "Nothing was saved.", Next: "Rename it, then try again.", Details: "in dir/new.txt"}
			}
			ws.saveErr = errors.New("the disk is full")
		}, after: func(t *testing.T, r *apiRig) {
			if len(r.ws.saved) != 0 {
				t.Errorf("checkpoints saved: %q", r.ws.saved)
			}
		}},
		// The page of somebody new: four hints, one at a time, and a look of
		// their own (W-11, W-12).
		{name: "hints", mod: func(o *Options) {
			managedPage(o)
			o.SaveLevel = nil
			o.Prefs = func() (string, uistate.Prefs, bool) { return "4711", uistate.Prefs{}, false }
			o.SavePrefs = func(p uistate.Prefs) error { kept = p; return nil }
			o.Backup = &app.BackupLink{State: func() app.BackupState {
				return app.BackupState{Repo: o.Repo, Editor: "Visual Studio", CanSign: true, Account: "asha-k", Time: time.Now(), Branch: "x"}
			}, SignOut: func(context.Context) error { return nil }, Later: func() {}}
			o.Editor = o.App.(*fakeWS).editor()
		}, after: func(t *testing.T, r *apiRig) {
			if kept.Level != "" || kept.Theme != "dark" || strings.Join(kept.Hints, " ") != "start checkpoint backup git" {
				t.Errorf("what is kept for the account: %+v", kept)
			}
		}},
		// Into Visual Studio and to the folder (S-05).
		{name: "opens", ws: func(ws *fakeWS) { ws.st.Files, ws.st.Ahead = nil, 0 }, mod: func(o *Options) {
			managedPage(o)
			o.Open = toOpen.link("Visual Studio")
		}, after: func(t *testing.T, r *apiRig) {
			if got := toOpen.took(); got != "open tools/Import & Export.sln, folder" {
				t.Errorf("opened: %s", got)
			}
		}},
		{name: "opensFolder", ws: func(ws *fakeWS) { ws.st.Files, ws.st.Ahead = nil, 0 }, mod: func(o *Options) {
			managedPage(o)
			o.Open = (&opener{err: errors.New("the folder is gone")}).link("")
		}},
		// Another program's history stops saving, and one press moves it (S-08).
		{name: "repair", mod: func(o *Options) {
			managedPage(o)
			ws, tries := o.App.(*fakeWS), 0
			ws.stErr = errors.New("a second repository")
			o.Repair = &app.RepairLink{Look: func() *app.SecondHistory {
				if tries > 1 {
					return nil
				}
				return &app.SecondHistory{Folder: `C:\x`, Steps: 2, Newest: time.Now()}
			},
				Aside: func() []string {
					if tries < 2 {
						return nil
					}
					return []string{`C:\Users\asha\AppData\Local\gitbox\managed\1\set-aside\20261224-213000`}
				},
				Do: func(context.Context) (string, error) {
					if tries++; tries == 1 {
						return "", &app.Problem{What: "Another program is using that history right now.", Safe: "Nothing was moved, and your files are as they were.", Next: "Close Visual Studio, then try again."}
					}
					ws.mu.Lock()
					ws.stErr = nil
					ws.mu.Unlock()
					return `C:\Users\asha\AppData\Local\gitbox\managed\1\set-aside\20261224-213000`, nil
				}}
		}},
		// Undoing was a mistake (T-04): back at once, and with a question for
		// a file that was changed since.
		{name: "bring", mod: managedPage, ws: func(ws *fakeWS) {
			ws.copy = "20270105-abc"
			ws.held = []app.CopyFile{{Path: "a.go", There: true, Had: true}, {Path: "Gone.aspx", There: true}}
		}, after: func(t *testing.T, r *apiRig) {
			if got := strings.Join(r.ws.took, " "); got != "bring:: bring:a.go:Gone.aspx" {
				t.Errorf("the page asked for %q", got)
			}
		}},
		// The last page of a first upload.
		{name: "arrived", mod: func(o *Options) {
			arrives(o)
			o.Databases = &app.DatabaseLink{
				List: func(context.Context) ([]app.Database, error) {
					return []app.Database{{Path: "App_Data/School.mdf", Copy: "App_Data/School.bak", Here: true}}, nil
				},
				Copy: func(context.Context, string) error {
					return &app.Problem{What: "There is no new copy of App_Data/School.mdf.", Safe: "The database is as it was.", Next: "Try again."}
				},
				Make: func(context.Context, string) error { return nil },
			}
		}},
		{name: "arrivedNotUploaded", mod: func(o *Options) {
			arrives(o)
			o.Arrived.Uploaded = false
			o.Arrived.Problem = &app.Problem{What: "GitHub did not take the upload.", Safe: "Your files are in the new folder on this PC.", Next: "Open the project and upload it from there."}
		}},
		// Slow, empty and failing answers (W-10).
		{name: "waits", mod: managedPage},
		{name: "signin", after: nil},
		{name: "teardown", after: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var srv *Server
			r := newAPIRig(t, func(o *Options) {
				if c.mod != nil {
					c.mod(o)
				}
				end := o.End
				o.End = func() {
					end()
					srv.Close()
				}
			})
			if c.ws != nil {
				c.ws(r.ws)
			}
			dir := t.TempDir()
			os.Chmod(dir, 0o700)
			var lerr error
			srv, lerr = Listen(Config{RuntimeDir: dir, API: r.api})
			if lerr != nil {
				t.Fatal(lerr)
			}
			if c.hold != nil {
				srv.srv.Handler = c.hold(srv)
			}
			go srv.Serve()
			t.Cleanup(func() { srv.Close() })
			base := "http://127.0.0.1:" + strconv.Itoa(srv.Port())
			if c.name == "signin" {
				r.api.ShowSignIn(&SignInCode{URI: "github.com/login/device", Code: "ABCD-1234", Expires: time.Now().Add(14*time.Minute + 30*time.Second)})
			}
			if c.name == "teardown" {
				r.api.Teardown(uiview.Teardown{What: "save a checkpoint", Ended: time.Now(), Destroyed: true,
					Steps: []uiview.TeardownStep{{Name: "stop processes", State: "done"}}})
				r.api.Teardown(uiview.Teardown{What: "upload", Ended: time.Now(), Destroyed: false,
					Steps: []uiview.TeardownStep{{Name: "stop processes", State: "done"}, {Name: "remove the session directory", State: "FAILED", Err: "device or resource busy", Tries: 3}}})
			}
			if c.name == "backup" || strings.HasPrefix(c.name, "connect") || c.name == "leave" {
				r.ws.backup.show = func(code bool) {
					if code {
						r.api.ShowSignIn(&SignInCode{URI: "github.com/login/device", Code: "ABCD-1234", Expires: time.Now().Add(14 * time.Minute)})
					} else {
						r.api.ShowSignIn(nil)
					}
					r.api.ShowBackup()
				}
				if c.name == "backup" {
					r.ws.backup.renews = true
					r.ws.backup.newCode = func() {
						r.api.ShowSignIn(&SignInCode{URI: "https://github.com/login/device", Code: "WXYZ-5678", Expires: time.Now().Add(15 * time.Minute)})
					}
					r.ws.backup.show(true)
				}
			}
			runPage(t, node, c.name, base, pageSignIn(t, srv, base))
			if c.after != nil {
				c.after(t, r)
			}
		})
	}
}

// lateRequest holds the page's request for the recovery copies, once the
// session is being left, until Gitbox has forgotten the sign-in. On a busy
// PC that happens by itself.
type lateRequest struct {
	leaving, refused atomic.Bool
	once             sync.Once
	came             chan struct{}
}

func (l *lateRequest) hold(s *Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l.leaving.Load() && r.URL.Path == "/api/recovery" {
			l.once.Do(func() { close(l.came) })
			for end := time.Now().Add(5 * time.Second); s.signedIn(r) && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			l.refused.Store(!s.signedIn(r))
		}
		s.ServeHTTP(w, r)
	})
}

// ends is a student's page with nothing that is only on this PC.
func ends(o *Options) {
	managedPage(o)
	o.Before = func(context.Context) Ending { return Ending{Title: "GitHub has your work", Safe: true} }
	o.Last = func(context.Context) ([]string, bool) { return []string{"GitHub has all your work."}, true }
}

// arrives is a student's page right after a first upload.
func arrives(o *Options) {
	managedPage(o)
	o.Editor = (&fakeWS{}).editor()
	o.Open = (&opener{solutions: []string{"CampusEvents.sln", "tools/Import & Export.sln"}}).link("Visual Studio")
	o.Arrived = &Arrived{Name: "CampusEvents", Folder: `C:\Users\a\source\repos\CampusEvents`, Old: longFolder, Uploaded: true,
		LeftOut: keyFiles(40), Databases: []string{"App_Data/School.mdf"}}
}

// runPage runs one of pagecheck.mjs's scenarios against a running server.
func runPage(t *testing.T, node, name, base, cookie string) {
	t.Helper()
	assets, _ := filepath.Abs("assets")
	script, _ := filepath.Abs("testdata/pagecheck.mjs")
	cmd := exec.Command(node, "--experimental-vm-modules", "--no-warnings", script)
	cmd.Env = append(os.Environ(), "GITBOX_BASE="+base, "GITBOX_COOKIE="+cookie, "GITBOX_ASSETS="+assets, "SCENARIO="+name)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s", err, errb.String())
	}
	var res struct{ Failures, Seen []string }
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("pagecheck: %v\n%s\n%s", err, out.String(), errb.String())
	}
	for _, f := range res.Failures {
		t.Error(f)
	}
	if t.Failed() || testing.Verbose() {
		for _, s := range res.Seen {
			t.Log(s)
		}
	}
}

var noName = &app.Problem{Kind: app.ProblemNoIdentity, What: "Git does not know your name and email, which every checkpoint records.", Safe: "Nothing was saved, and your files are as they were.", Next: "Sign in to GitHub first."}

func connects(o *Options) {
	o.Trusted = &uiview.Trusted{Path: `C:\Users\ada\source\repos\WebShop`, Facts: []string{"First fact."}, Managed: true}
	o.EditCommand, o.Contract, o.Sandbox, o.Diagnose = "", nil, "none: Managed Mode has no sandbox", nil
	o.Backup = backupLink(o.App.(*fakeWS))
}

// backupRig is what the page did with the backup; show tells it that
// something changed, with a code or without.
type backupRig struct {
	calls   []string
	show    func(code bool)
	renews  bool
	newCode func()
}

func backupLink(ws *fakeWS) *app.BackupLink {
	at := time.Date(2026, 12, 23, 9, 5, 0, 0, time.Local)
	var mu sync.Mutex
	st := app.BackupState{Repo: "octo/web", Editor: "Visual Studio", CanSign: true}
	did := func(what string) { ws.backup.calls = append(ws.backup.calls, what) }
	return &app.BackupLink{
		State: func() app.BackupState { mu.Lock(); defer mu.Unlock(); return st },
		Later: func() { mu.Lock(); did("later"); mu.Unlock(); ws.backup.show(false) },
		SignIn: func(context.Context) error {
			if ws.backup.renews { // the first "Get a new code" only brings one
				ws.backup.renews = false
				mu.Lock()
				did("signin")
				mu.Unlock()
				ws.backup.newCode()
				return nil
			}
			mu.Lock()
			did("signin")
			st.Account, st.Time, st.Unsaved = "ada", at, []string{"Site.css"}
			st.Earlier = []app.EarlierBackup{{ID: "one", Time: at, Branch: "main"}, {ID: "two", Time: at, Here: true, Unsaved: []string{"a.cs"}}}
			mu.Unlock()
			ws.backup.show(false)
			return nil
		},
		SignOut: func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			did("signout")
			st.Account, st.Why = "", "Gitbox signed out of GitHub at 09:07."
			return nil
		},
		BringBack: func(_ context.Context, id string) (*gitop.Moved, error) {
			mu.Lock()
			defer mu.Unlock()
			did("bring:" + id)
			if len(ws.backup.calls) == 5 {
				return nil, &app.Problem{What: "The project has changes of its own that are in no checkpoint.", Next: "Save a checkpoint of them first, then try again."}
			}
			st.Earlier = st.Earlier[1:]
			return &gitop.Moved{Branch: "main"}, nil
		},
		Delete: func(_ context.Context, id string) error {
			mu.Lock()
			defer mu.Unlock()
			did("delete:" + id)
			st.Earlier = nil
			return nil
		},
	}
}

// pageSignIn signs in as the browser would, from the launch file, and
// returns the cookie as name=value.
func pageSignIn(t *testing.T, s *Server, base string) string {
	t.Helper()
	b, err := os.ReadFile(s.LaunchPath())
	if err != nil {
		t.Fatal(err)
	}
	m := tokenRE.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal("no token in the launch file")
	}
	req, _ := http.NewRequest("POST", base+"/auth", strings.NewReader("t="+m[1]))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "null")
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(resp.Cookies()) != 1 {
		t.Fatalf("sign-in: %d, cookies %v", resp.StatusCode, resp.Cookies())
	}
	c := resp.Cookies()[0]
	return c.Name + "=" + c.Value
}

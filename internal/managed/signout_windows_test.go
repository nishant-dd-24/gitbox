package managed

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/nishant-dd-24/gitbox/internal/auth"
	"github.com/nishant-dd-24/gitbox/internal/courier"
	"github.com/nishant-dd-24/gitbox/internal/gitop"
)

// The student is away: their work goes to GitHub, the sign-in ends, and
// they can sign in again when they are back.
func TestSignOutAndBack(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	s := o.begin(nil)
	o.write("a.txt", "2\r\n")
	if err := s.BackUpNow(t.Context()); err != nil || o.hub.SignIns() != 0 || len(o.onGitHub()) != 0 {
		t.Errorf("nobody is signed in: %v, %d sign-ins, %q", err, o.hub.SignIns(), o.onGitHub())
	}
	o.signIn()
	back := o.gh.Away()
	if _, err := o.p.Fetch(t.Context(), o.gh); !errors.Is(err, ErrAway) {
		t.Errorf("something new while signing out: %v", err)
	}
	if err := s.BackUpNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := o.at(o.there, "show", courier.BackupRef(s.ID, 4711)+":a.txt"); got != "2" {
		t.Errorf("the backup has %q", got)
	}
	r, g, err := o.gh.SignOut(t.Context())
	if err != nil || g == nil || r.Result != auth.RevokeConfirmed || !o.hub.Revoked() || o.gh.Grant() != nil {
		t.Errorf("signing out: %+v %v, %v, taken back: %v", r, g, err, o.hub.Revoked())
	}
	if r, g, err := o.gh.SignOut(t.Context()); r != nil || g != nil || err != nil {
		t.Errorf("a second time: %+v %v %v", r, g, err)
	}
	back()
	if st := s.Backups.State(); st.Account != "" || st.Time.IsZero() {
		t.Errorf("the backup says %+v", st)
	}
	o.save("Two", "a.txt")
	o.must(gitop.Request{Op: gitop.OpPush, Branch: "main"})
	if o.hub.SignIns() != 2 || o.at(o.there, "show", "main:a.txt") != "2" {
		t.Errorf("back again: %d sign-ins", o.hub.SignIns())
	}
}

// The last backup counts on none that is still on its way.
func TestBackUpNowWaits(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	s := o.begin(nil)
	o.signIn()
	o.write("a.txt", "2\r\n")
	if err := s.CopyNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	at, on := make(chan struct{}, 9), make(chan struct{})
	o.hub.Before(func(r *http.Request) {
		if r.Method == "POST" {
			at <- struct{}{}
			<-on
		}
	})
	go s.Backups.send(context.Background(), true)
	<-at
	done := make(chan error, 1)
	go func() { done <- s.BackUpNow(context.Background()) }()
	select {
	case err := <-done:
		t.Errorf("it did not wait: %v", err)
	case <-time.After(3 * time.Second):
	}
	close(on)
	if err := <-done; err != nil || s.Backups.State().Time.IsZero() {
		t.Errorf("%v, %+v", err, s.Backups.State())
	}
}

// The end of a session does not wait for a phone. Whatever began the
// sign-in, the code goes, and the last copy is made at once.
func TestFinishWhileTheCodeIsShown(t *testing.T) {
	for name, begin := range map[string]func(o *online) error{
		"asked at the start": func(o *online) error { _, err := o.gh.SignIn(context.Background()); return err },
		"asked by an upload": func(o *online) error {
			_, err := o.do(gitop.Request{Op: gitop.OpPush, Branch: "main"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnline(t)
			o.teammate("main", map[string]string{"a.txt": "1\n"})
			o.clone()
			s := o.begin(nil)
			o.write("a.txt", "2\r\n")
			o.save("Two", "a.txt")
			o.write("a.txt", "3\r\n")
			o.hub.Answer(`{"error":"authorization_pending"}`)
			before, got := o.codes, make(chan error, 1)
			go func() { got <- begin(o) }()
			for end := time.Now().Add(10 * time.Second); o.codes == before && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			}
			if o.codes == before {
				t.Fatal("no code was shown")
			}
			start := time.Now()
			if err := s.Finish(t.Context()); err != nil {
				t.Error(err)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("it waited %v", d)
			}
			if err := <-got; !errors.Is(err, ErrLater) && !errors.Is(err, ErrAway) {
				t.Errorf("the sign-in: %v", err)
			}
		})
	}
}

// A sign-out waits for nobody: not for a download that takes long, nor for
// a phone, nor for a GitHub that does not answer.
func TestSignOutNow(t *testing.T) {
	o := newOnline(t)
	o.teammate("main", map[string]string{"a.txt": "1\n"})
	o.clone()
	o.begin(nil)
	o.signIn()
	at := make(chan struct{}, 9)
	o.hub.Before(func(r *http.Request) {
		if r.Method == "POST" {
			io.Copy(io.Discard, r.Body)
			at <- struct{}{}
			<-r.Context().Done()
		}
	})
	o.teammate("main", map[string]string{"a.txt": "2\n"})
	got := make(chan error, 1)
	go func() { _, err := o.p.Fetch(context.Background(), o.gh); got <- err }()
	<-at
	start := time.Now()
	r, g, err := o.gh.SignOut(t.Context())
	if err != nil || g == nil || r.Result != auth.RevokeConfirmed || time.Since(start) > 3*time.Second {
		t.Errorf("during a download: %+v, %v after %v", r, err, time.Since(start))
	}
	if err := <-got; !errors.Is(err, ErrAway) {
		t.Errorf("the download: %v", err)
	}
	o.hub.Before(nil)

	// The code is on the screen.
	o.hub.Answer(`{"error":"authorization_pending"}`)
	go func() { _, err := o.gh.SignIn(context.Background()); got <- err }()
	for end := time.Now().Add(10 * time.Second); o.codes < 2 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if _, g, err = o.gh.SignOut(t.Context()); g != nil || err != nil {
		t.Errorf("while the code is shown: %v %v", g, err)
	}
	if err := <-got; !errors.Is(err, ErrLater) && !errors.Is(err, ErrAway) {
		t.Errorf("the sign-in: %v", err)
	}
	o.hub.Answer("")

	// Hardly any time, and something is stuck.
	o.signIn()
	o.gh.mu.Lock()
	ctx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	start = time.Now()
	if _, g, err = o.gh.SignOut(ctx); g == nil || err == nil || time.Since(start) > 2*time.Second || o.gh.Grant() != nil {
		t.Errorf("stuck: %v %v after %v", g, err, time.Since(start))
	}
	o.gh.mu.Unlock()
}

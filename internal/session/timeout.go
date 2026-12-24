//go:build !windows

package session

import (
	"fmt"
	"sync/atomic"
	"time"
)

// ExitTimeout is the session's exit status when a time limit ended it
// (the convention of timeout(1)).
const ExitTimeout = 124

// ExitGitbox is the session's exit status when Gitbox itself failed
// (D-050); it equals cli.ExitGitbox.
const ExitGitbox = 125

// activity records the last time terminal input or output passed through
// the supervisor.
type activity struct{ last atomic.Int64 }

func (a *activity) touch() { a.last.Store(time.Now().UnixNano()) }
func (a *activity) since() time.Duration {
	return time.Since(time.Unix(0, a.last.Load()))
}

// watchTimeouts ends the session through end once it has run for total,
// or once the terminal has seen no input or output for idle (only when
// act is not nil, i.e. interactive sessions). Zero disables a limit. The
// returned function stops the watch.
func watchTimeouts(total, idle time.Duration, act *activity, end func(*Terminated)) func() {
	if act == nil {
		idle = 0
	}
	if total <= 0 && idle <= 0 {
		return func() {}
	}
	stop := make(chan struct{})
	start := time.Now()
	if act != nil {
		act.touch()
	}
	tick := time.Second
	for _, d := range []time.Duration{total, idle} {
		if d > 0 && d/4 < tick {
			tick = max(d/4, time.Millisecond)
		}
	}
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if total > 0 && time.Since(start) >= total {
					end(&Terminated{Reason: fmt.Sprintf("time limit of %s reached", human(total)), Code: ExitTimeout})
					return
				}
				if idle > 0 && act.since() >= idle {
					end(&Terminated{Reason: fmt.Sprintf("no terminal activity for %s", human(idle)), Code: ExitTimeout})
					return
				}
			}
		}
	}()
	return func() { close(stop) }
}

// human formats whole minutes as "30 minutes" and anything else as Go does.
func human(d time.Duration) string {
	switch {
	case d == time.Minute:
		return "1 minute"
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}

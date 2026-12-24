package winsys

import (
	"testing"
	"time"
)

func TestSinceInput(t *testing.T) {
	up := Uptime()
	idle, err := SinceInput()
	if err != nil {
		t.Skip("no input to ask for here: ", err)
	}
	if idle < 0 || idle > up+time.Minute {
		t.Errorf("no input for %v, %v after the start", idle, up)
	}
	time.Sleep(50 * time.Millisecond)
	if again := Uptime(); again <= up || again > up+time.Minute {
		t.Errorf("the PC runs for %v, and then for %v", up, again)
	}
}

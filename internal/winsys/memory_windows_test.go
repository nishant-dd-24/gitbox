package winsys

import (
	"runtime"
	"testing"
)

func TestPages(t *testing.T) {
	const n = 4096
	mem, err := AllocPages(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(mem) != n {
		t.Fatalf("%d bytes", len(mem))
	}
	for i, b := range mem {
		if b != 0 {
			t.Fatalf("byte %d is %d", i, b)
		}
		mem[i] = byte(i)
	}
	if err := LockPages(mem); err != nil {
		t.Errorf("lock: %v", err)
	}
	if err := ExcludeFromReports(mem); err != nil {
		t.Errorf("exclude from error reports: %v", err)
	}
	runtime.GC()
	for i, b := range mem {
		if b != byte(i) {
			t.Fatalf("byte %d changed to %d", i, b)
		}
	}
	if err := IncludeInReports(mem); err != nil {
		t.Errorf("end the exclusion: %v", err)
	}
	if err := UnlockPages(mem); err != nil {
		t.Errorf("unlock: %v", err)
	}
	if err := FreePages(mem); err != nil {
		t.Errorf("free: %v", err)
	}
	// Freed twice is an error and not a crash, so the first one worked.
	if err := FreePages(mem); err == nil {
		t.Error("the pages were still there after they were freed")
	}
}

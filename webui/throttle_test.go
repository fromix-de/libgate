package webui

import (
	"testing"
	"time"
)

func TestThrottle(t *testing.T) {
	now := time.Now()
	limit := newThrottle(3, 30*time.Second, 5*time.Minute)
	for i := range 3 {
		if limit.begin("a", now) != 0 {
			t.Fatalf("attempt %d has to wait", i+1)
		}
	}
	if wait := limit.begin("a", now); wait != 30*time.Second {
		t.Fatalf("after three failures: %s", wait)
	}
	if limit.begin("b", now) != 0 {
		t.Fatal("another key has to wait")
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	wait := 30 * time.Second
	for _, next := range want {
		now = now.Add(wait)
		if limit.begin("a", now) != 0 {
			t.Fatal("refused after the wait")
		}
		if wait = limit.begin("a", now); wait != next {
			t.Fatalf("wait %s, want %s", wait, next)
		}
	}
	limit.clear("a")
	if limit.begin("a", now) != 0 || limit.begin("a", now) != 0 {
		t.Fatal("not cleared")
	}
	limit.clear("a")
	for range 5 {
		if limit.begin("a", now) != 0 {
			t.Fatal("an attempt taken back counts")
		}
		limit.undo("a")
	}
	// A long pause forgets the failures.
	for limit.begin("c", now) == 0 {
	}
	now = now.Add(time.Hour)
	if limit.begin("c", now) != 0 || limit.begin("c", now) != 0 {
		t.Fatal("failures kept after a pause")
	}
}

// TestThrottleFull checks that invented names neither fill the memory nor end
// the wait of another name.
func TestThrottleFull(t *testing.T) {
	now := time.Now()
	limit := newThrottle(3, 30*time.Second, 5*time.Minute)
	fail := func(key string) {
		for limit.begin(key, now) == 0 {
		}
	}
	fail("admin")
	for i := range 3 * maxThrottled {
		now = now.Add(time.Nanosecond)
		limit.begin(time.Duration(i).String(), now)
	}
	if limit.begin("admin", now) == 0 {
		t.Fatal("invented names ended the wait")
	}
	for i := range 2 * maxThrottled {
		fail("x" + time.Duration(i).String())
	}
	if len(limit.entries) > maxThrottled+1 || limit.begin("admin", now) == 0 {
		t.Fatalf("%d entries", len(limit.entries))
	}
	if limit.begin("new", now) == 0 {
		t.Fatal("no wait for a name without an entry")
	}
	now = now.Add(time.Hour)
	if limit.begin("new", now) != 0 || limit.begin("admin", now) != 0 {
		t.Fatal("still refused after the waits")
	}
}

package webui

import (
	"maps"
	"sync"
	"time"
)

// throttle slows down guessing: after some failures in a row the next attempt
// for the same key has to wait, longer with every further failure. The wait
// has a limit, so that nobody can lock an account for good.
type throttle struct {
	free       int           // failures without a wait
	first, max time.Duration // waits

	mu      sync.Mutex
	entries map[string]*attempts
}

type attempts struct {
	failures int
	until    time.Time
}

// maxThrottled limits the memory an attacker can fill with invented names.
// Names beyond it share the entry sharedKey.
const (
	maxThrottled = 4096
	sharedKey    = ""
)

func newThrottle(free int, first, max time.Duration) *throttle {
	return &throttle{free: free, first: first, max: max, entries: map[string]*attempts{}}
}

// begin counts an attempt as failed until clear is called, so that attempts
// at the same time count as well. It returns how long to wait, 0 to go on.
func (t *throttle) begin(key string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries[key] == nil {
		if !t.room(now) {
			key = sharedKey
		}
		if t.entries[key] == nil {
			t.entries[key] = &attempts{}
		}
	}
	entry := t.entries[key]
	if wait := entry.until.Sub(now); wait > 0 {
		return wait
	}
	// A pause after the last wait starts the count again.
	if entry.failures >= t.free && now.Sub(entry.until) > t.max {
		entry.failures = 0
	}
	entry.failures++
	entry.until = now
	if over := entry.failures - t.free; over >= 0 {
		wait := t.max
		if over < 16 {
			wait = min(t.first<<over, t.max)
		}
		entry.until = now.Add(wait)
	}
	return 0
}

// clear forgets the failures after a successful attempt.
func (t *throttle) clear(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
}

// undo takes an attempt back that nobody has judged.
func (t *throttle) undo(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.entries[key]
	if entry == nil {
		return
	}
	if entry.failures--; entry.failures < t.free {
		entry.until = time.Time{}
	}
}

// room makes room for a new entry, first from entries without recent failures,
// then from those that have no wait running. A running wait is never forgotten:
// an attacker could end it with invented names.
func (t *throttle) room(now time.Time) bool {
	for _, age := range []time.Duration{t.max, 0} {
		if len(t.entries) < maxThrottled {
			return true
		}
		maps.DeleteFunc(t.entries, func(_ string, entry *attempts) bool { return now.Sub(entry.until) > age })
	}
	return len(t.entries) < maxThrottled
}

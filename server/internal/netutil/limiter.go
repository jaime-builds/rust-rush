package netutil

import (
	"sync"
	"time"
)

// WindowLimiter counts events per key (a visitor IP) inside a sliding time
// window, e.g. "10 failed logins per 15 minutes". Safe for concurrent use.
// Old entries are pruned on every call, so the map can't grow without bound.
type WindowLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	events map[string][]time.Time
	Now    func() time.Time // clock; tests move it
}

// NewWindowLimiter allows max events per key per window.
func NewWindowLimiter(max int, window time.Duration) *WindowLimiter {
	return &WindowLimiter{max: max, window: window, events: make(map[string][]time.Time), Now: time.Now}
}

func (l *WindowLimiter) pruneLocked(now time.Time) {
	cutoff := now.Add(-l.window)
	for key, times := range l.events {
		kept := times[:0]
		for _, t := range times {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.events, key)
		} else {
			l.events[key] = kept
		}
	}
}

// Reserve checks key's allowance and, if there is room, records one event,
// in one locked step. A separate check and count would let a parallel burst
// through when the work in between is slow (a password hash): every request
// would see "not blocked" before any of them was counted. Returns false,
// recording nothing, when key has used up its allowance.
func (l *WindowLimiter) Reserve(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	l.pruneLocked(now)
	if len(l.events[key]) >= l.max {
		return false
	}
	l.events[key] = append(l.events[key], now)
	return true
}

// Release takes back one event recorded by Reserve, for an attempt that
// turned out not to count (bad input, a server error, a success where only
// failures are counted).
func (l *WindowLimiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if times := l.events[key]; len(times) > 1 {
		l.events[key] = times[:len(times)-1]
	} else {
		delete(l.events, key)
	}
}

// Count returns key's events inside the window.
func (l *WindowLimiter) Count(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(l.Now())
	return len(l.events[key])
}

// Reset forgets key's events (a successful login clears its failures).
func (l *WindowLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.events, key)
}

// Window is the limiter's window, for Retry-After headers.
func (l *WindowLimiter) Window() time.Duration { return l.window }

package netutil

import (
	"testing"
	"time"
)

func TestWindowLimiterReserveRelease(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	l := NewWindowLimiter(2, time.Minute)
	l.Now = func() time.Time { return now }

	if !l.Reserve("a") || !l.Reserve("a") {
		t.Fatal("first two reservations refused")
	}
	if l.Reserve("a") {
		t.Fatal("third reservation allowed past max 2")
	}
	if !l.Reserve("b") {
		t.Fatal("another key shares a's allowance")
	}
	l.Release("a")
	if got := l.Count("a"); got != 1 {
		t.Fatalf("count after release = %d, want 1", got)
	}
	if !l.Reserve("a") {
		t.Fatal("released slot not reusable")
	}
	l.Reset("a")
	if got := l.Count("a"); got != 0 {
		t.Fatalf("count after reset = %d, want 0", got)
	}
	l.Release("a") // nothing to release: must not panic or go negative
	if !l.Reserve("a") || !l.Reserve("a") || l.Reserve("a") {
		t.Fatal("allowance wrong after releasing an empty key")
	}
	now = now.Add(time.Minute + time.Second)
	if !l.Reserve("a") {
		t.Fatal("window did not roll over")
	}
}

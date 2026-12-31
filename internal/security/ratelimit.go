package security

import (
	"math"
	"slices"
	"strconv"
	"sync"
	"time"
)

// RateLimiter counts attempts per caller-provided key, usually a client's
// address, over a sliding window. It is intentionally in-memory and
// single-process: callers that need cross-process throttling should provide
// their own middleware or service-level protection.
type RateLimiter struct {
	mu          sync.Mutex
	maxAttempts int
	window      time.Duration
	attempts    map[string][]time.Time
}

// NewRateLimiter constructs a per-key sliding-window limiter. A key may take
// an attempt while fewer than maxAttempts of its own are held or counted
// within window.
func NewRateLimiter(maxAttempts int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		maxAttempts: maxAttempts,
		window:      window,
		attempts:    make(map[string][]time.Time),
	}
}

// Attempt is one attempt a key holds. End gives it back unless Count was
// called, so an attempt that turns out not to matter, such as a login that
// succeeds, costs its key nothing.
type Attempt struct {
	limiter *RateLimiter
	key     string
	at      time.Time
	counted bool
}

// Take reserves an attempt for key before its outcome is known, so requests
// that arrive together cannot pass the limit together. The caller defers End.
// When key has none left, ok is false and wait is how long until it has.
func (l *RateLimiter) Take(key string) (attempt *Attempt, wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-l.window)
	kept := slices.DeleteFunc(l.attempts[key], func(at time.Time) bool { return !at.After(cutoff) })
	if len(kept) >= l.maxAttempts {
		l.attempts[key] = kept
		return nil, kept[0].Sub(cutoff), false
	}
	l.attempts[key] = append(kept, now)
	return &Attempt{limiter: l, key: key, at: now}, 0, true
}

// Count makes the attempt stay against its key for the whole window.
func (a *Attempt) Count() { a.counted = true }

// End gives the attempt back unless it was counted.
func (a *Attempt) End() {
	if a.counted {
		return
	}
	l := a.limiter
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.attempts[a.key]
	if i := slices.Index(kept, a.at); i >= 0 {
		kept = slices.Delete(kept, i, i+1)
	}
	if len(kept) == 0 {
		// Keep no entry for a key that never fails.
		delete(l.attempts, a.key)
		return
	}
	l.attempts[a.key] = kept
}

// RetryAfter is wait as a Retry-After value: whole seconds, rounded up, so a
// client that waits that long is not refused again.
func RetryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

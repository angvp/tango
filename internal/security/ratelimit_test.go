package security

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fail takes an attempt for key and counts it.
func fail(t *testing.T, l *RateLimiter, key string) {
	t.Helper()
	attempt, _, ok := l.Take(key)
	if !ok {
		t.Fatalf("Take(%q) refused, want allowed", key)
	}
	attempt.Count()
	attempt.End()
}

func refused(l *RateLimiter, key string) bool {
	attempt, _, ok := l.Take(key)
	if ok {
		attempt.End()
	}
	return !ok
}

func TestRateLimiterRefusesPastItsLimitPerKey(t *testing.T) {
	limiter := NewRateLimiter(5, time.Minute)
	for range 5 {
		fail(t, limiter, "1.2.3.4")
	}
	if !refused(limiter, "1.2.3.4") {
		t.Error("the sixth attempt was allowed")
	}
	if refused(limiter, "5.6.7.8") {
		t.Error("another key was refused")
	}
	if refused(NewRateLimiter(5, time.Minute), "1.2.3.4") {
		t.Error("another limiter shares the count")
	}
}

func TestRateLimiterSaysWhenToComeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := NewRateLimiter(2, time.Hour)
		fail(t, limiter, "k")
		time.Sleep(10 * time.Minute)
		fail(t, limiter, "k")
		_, wait, ok := limiter.Take("k")
		if ok || wait != 50*time.Minute {
			t.Fatalf("Take = %v, wait %v; want a refusal until the oldest expires in 50m", ok, wait)
		}
		time.Sleep(wait)
		if refused(limiter, "k") {
			t.Fatal("refused after waiting as told")
		}
	})
}

func TestAnAttemptThatIsNotCountedIsGivenBack(t *testing.T) {
	limiter := NewRateLimiter(1, time.Minute)
	for i := range 100 {
		attempt, _, ok := limiter.Take(fmt.Sprintf("10.0.0.%d", i%3))
		if !ok {
			t.Fatalf("attempt %d refused, want every earlier one given back", i)
		}
		attempt.End()
	}
	if len(limiter.attempts) != 0 {
		t.Fatalf("limiter holds %d keys, want 0", len(limiter.attempts))
	}
}

func TestAttemptsThatArriveTogetherCannotPassTogether(t *testing.T) {
	limiter := NewRateLimiter(5, time.Minute)
	var allowed atomic.Int32
	var group sync.WaitGroup
	for range 50 {
		group.Go(func() {
			if attempt, _, ok := limiter.Take("k"); ok {
				allowed.Add(1)
				attempt.Count()
				attempt.End()
			}
		})
	}
	group.Wait()
	if got := allowed.Load(); got != 5 {
		t.Fatalf("%d of 50 simultaneous attempts passed, want 5", got)
	}
}

func TestRetryAfterRoundsUp(t *testing.T) {
	for wait, want := range map[time.Duration]string{0: "1", time.Millisecond: "1", 59*time.Second + 1: "60", time.Hour: "3600"} {
		if got := RetryAfter(wait); got != want {
			t.Errorf("RetryAfter(%v) = %s, want %s", wait, got, want)
		}
	}
}

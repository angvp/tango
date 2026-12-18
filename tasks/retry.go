package tasks

import (
	"errors"
	"math/rand/v2"
	"strings"
	"time"
)

const (
	defaultMaxAttempts = 10
	backoffBase        = 10 * time.Second
	backoffCap         = time.Hour
	// maxErrorText is how much of a failure's text is kept with the Task.
	maxErrorText = 4000
)

// policy is how the worker treats one kind's Tasks.
type policy struct {
	lease       time.Duration
	maxAttempts int
	backoff     func(attempt int) time.Duration
}

// defaultPolicy is for a tango.TaskKind that Define did not make.
func defaultPolicy() policy {
	return policy{lease: defaultTimeout + leaseMargin, maxAttempts: defaultMaxAttempts, backoff: DefaultBackoff}
}

// MaxAttempts sets how many times a Task of the kind is tried before it is
// dead. The default, also for a value that is not positive, is 10.
func MaxAttempts(n int) KindOption {
	return func(c *kindConfig) { c.maxAttempts = n }
}

// Backoff sets how long to wait after the failed attempt numbered attempt,
// counting from 1. The default is DefaultBackoff.
func Backoff(wait func(attempt int) time.Duration) KindOption {
	return func(c *kindConfig) { c.backoff = wait }
}

// DefaultBackoff doubles from ten seconds up to an hour, and returns a random
// wait between half of that and all of it, so Tasks that failed together do
// not return together.
func DefaultBackoff(attempt int) time.Duration {
	full := backoffBase
	for i := 1; i < attempt && full < backoffCap; i++ {
		full *= 2
	}
	full = min(full, backoffCap)
	return full/2 + rand.N(full/2+1)
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }

func (e *permanentError) Unwrap() error { return e.err }

// Permanent marks err as one that trying again cannot fix: a handler that
// returns it sends its Task to dead-letter at once. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent reports whether err, or an error it wraps, was marked with
// Permanent.
func IsPermanent(err error) bool {
	var permanent *permanentError
	return errors.As(err, &permanent)
}

// errorText is err's text as a column can hold it.
func errorText(err error) string {
	text := strings.ToValidUTF8(strings.ReplaceAll(err.Error(), "\x00", ""), "")
	if runes := []rune(text); len(runes) > maxErrorText {
		text = string(runes[:maxErrorText])
	}
	return text
}

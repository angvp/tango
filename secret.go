package tango

import (
	"fmt"
	"log/slog"
)

// Environment names for Config.Environment. The field is a free string, so
// an app may use any other name ("qa", "demo"); only Production switches the
// deploy audit on.
const (
	Production  = "production"
	Development = "development"
	Staging     = "staging"
)

const redacted = "[REDACTED]"

// Secret is key material that must never reach a log, a printed config or an
// encoded value. Every formatting verb, slog, JSON and text encoding print a
// fixed placeholder; only Bytes returns the value.
type Secret string

// Len is the secret's length in bytes of text.
func (s Secret) Len() int { return len(s) }

// Bytes returns a copy of the secret's bytes.
func (s Secret) Bytes() []byte { return []byte(s) }

// String returns a placeholder, never the value.
func (s Secret) String() string { return redacted }

// GoString returns a placeholder, never the value.
func (s Secret) GoString() string { return redacted }

// Format prints a placeholder under every verb, so %x, %q and %#v cannot leak.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// LogValue keeps the value out of slog output.
func (s Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON encodes a placeholder.
func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// MarshalText encodes a placeholder.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

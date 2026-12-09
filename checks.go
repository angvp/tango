package tango

// AppCheck is one advisory finding contributed by an App. A nil Err means
// the check passed. Named AppCheck (not Check) to avoid colliding with the
// existing package-level Check(Config) error function.
type AppCheck struct {
	Description string
	Err         error
	// Level says what a non-nil Err means. The zero value is Failure, so a
	// check written before levels existed behaves as it always did.
	Level CheckLevel
}

// CheckLevel is how seriously `tango check` takes an AppCheck's Err.
type CheckLevel int

const (
	// Failure makes `tango check` fail. It is the zero value.
	Failure CheckLevel = iota
	// Warning is printed by `tango check` and leaves its exit status alone.
	Warning
)

// Checker is an optional capability an App may implement to contribute
// advisory checks surfaced by Registry.Checks (and, in turn, `tango check`).
// Implementing Checker is never required.
type Checker interface {
	Checks() []AppCheck
}

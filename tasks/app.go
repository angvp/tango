package tasks

import (
	"fmt"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
)

// New constructs the tasks application over store, with every kind the
// application has a handler for.
func New(store *db.Store, kinds ...Definition) tango.App {
	return tango.NewApp("tasks", func(registry *tango.Registry) error {
		if err := validateKinds(kinds); err != nil {
			return err
		}
		registry.SetStore(store)
		return registry.Models().Register(TaskRecord{})
	})
}

func validateKinds(kinds []Definition) error {
	seen := make(map[string]bool, len(kinds))
	for _, kind := range kinds {
		if kind == nil {
			return fmt.Errorf("%w: nil definition", ErrInvalidKind)
		}
		name := kind.kindName()
		if err := validateKindName(name); err != nil {
			return err
		}
		if !kind.hasHandler() {
			return fmt.Errorf("%w: %q", ErrNoHandler, name)
		}
		if seen[name] {
			return fmt.Errorf("%w: %q", ErrDuplicateKind, name)
		}
		seen[name] = true
	}
	return nil
}

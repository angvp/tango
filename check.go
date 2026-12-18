package tango

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/angvp/tango/migration"
)

func environmentLine(env string) string {
	switch {
	case env == "":
		return ""
	case isProduction(env):
		return "environment: " + env + "\n"
	}
	return "environment: " + env + " (no deploy audit rules apply)\n"
}

// isProduction reports whether env names the production tier.
func isProduction(env string) bool { return strings.EqualFold(strings.TrimSpace(env), Production) }

// Check validates that the configured app registry can boot, compile routes,
// and pass every AppCheck contributed by installed apps.
func Check(config Config) error { return CheckTo(config, io.Discard) }

// CheckTo is Check, and first prints to w the deployment tier it read, so a
// misspelt TANGO_ENV is visible instead of silently skipping the audit. A
// config with no Environment prints nothing.
func CheckTo(config Config, w io.Writer) error {
	if line := environmentLine(config.Environment); line != "" {
		fmt.Fprint(w, line)
	}
	registry, err := BuildRegistry(config)
	if err != nil {
		return err
	}

	if err := registry.RunRegistration(); err != nil {
		return err
	}

	if err := registry.Models().ValidateForeignKeys(); err != nil {
		return err
	}

	if err := registry.Models().ValidateRelations(); err != nil {
		return err
	}

	if err := migration.ValidateModels(migration.ModelsFromMeta(registry.Models().All())); err != nil {
		return err
	}

	if _, err := registry.Routes().Handler(); err != nil {
		return err
	}

	checks := registry.Checks()
	if isProduction(config.Environment) {
		checks = append(checks, productionAudit(config)...)
	}
	printWarnings(w, checks)
	return checkAppChecks(checks)
}

func checkAppChecks(checks []AppCheck) error {
	var failures []string
	for _, check := range checks {
		if check.Err == nil || check.Level == Warning {
			continue
		}
		description := check.Description
		if description == "" {
			description = "unnamed app check"
		}
		failures = append(failures, fmt.Sprintf("%s: %v", description, check.Err))
	}
	if len(failures) == 0 {
		return nil
	}
	return errors.New("tango check failed: " + strings.Join(failures, "; "))
}

package tango

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/angvp/tango/internal/schemaattr"
	"github.com/angvp/tango/migration"
)

// DumpModels boots config's registry and returns its registered models in
// the dialect-agnostic shape `tango makemigrations` diffs against. This is
// the documented convention behind the "-tango-dump-models" flag: an app's
// main.go handling that flag calls DumpModels, JSON-encodes the result to
// stdout, and exits — mirroring the "-check" flag convention.
func DumpModels(config Config) ([]migration.Model, error) {
	registry, err := BuildRegistry(config)
	if err != nil {
		return nil, err
	}

	if err := registry.RunRegistration(); err != nil {
		return nil, err
	}

	models := migration.ModelsFromMeta(registry.Models().All())
	if err := migration.ValidateModels(models); err != nil {
		return nil, err
	}
	// A tango CLI older than v0.10.0 would drop the exact-schema attributes
	// silently, so the models are only released to a CLI that says it knows
	// them by passing the handshake token after -tango-dump-models.
	if field, ok := schemaattr.ModelField(models); ok && dumpFlagGiven(os.Args[1:]) && !slices.Contains(os.Args[1:], schemaattr.HandshakeArg) {
		return nil, fmt.Errorf("tango: %s uses an exact-schema attribute (int4, naive, notnull, default=, unique= or index= with a name) that this tango CLI cannot read; install tango CLI v0.10.0 or later and run tango makemigrations again", field)
	}
	// The exact-schema token is not enough for a composite declaration: a
	// v0.10 CLI sends it and would still drop the declarations silently.
	if declaration, ok := schemaattr.ModelIndex(models); ok && dumpFlagGiven(os.Args[1:]) && !slices.Contains(os.Args[1:], schemaattr.CompositeHandshakeArg) {
		return nil, fmt.Errorf("tango: %s declares a composite index or unique constraint that this tango CLI cannot read; use a tanGO CLI version that supports composite indexes and run tango makemigrations again", declaration)
	}
	// A CLI without model.Decimal would drop the size and write the column
	// as text, so a decimal field needs its own token too.
	if field, ok := schemaattr.ModelDecimal(models); ok && dumpFlagGiven(os.Args[1:]) && !slices.Contains(os.Args[1:], schemaattr.DecimalHandshakeArg) {
		return nil, fmt.Errorf("tango: %s is a model.Decimal field that this tango CLI cannot read; use a tanGO CLI version that supports model.Decimal and run tango makemigrations again", field)
	}
	return models, nil
}

// dumpFlagGiven reports whether args ask for the model dump, in any spelling
// the flag package accepts. A direct DumpModels call under an argv without it,
// as a test makes, is not a dump a CLI reads, so it is not gated.
func dumpFlagGiven(args []string) bool {
	for _, arg := range args {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if name != "tango-dump-models" || !strings.HasPrefix(arg, "-") {
			continue
		}
		if !hasValue {
			return true
		}
		if on, err := strconv.ParseBool(value); err == nil && on {
			return true
		}
	}
	return false
}

// OpenAPIProvider is implemented by an installed app that can produce the
// project's OpenAPI document; the openapi package's app does. It is the
// capability behind `tango openapi`.
type OpenAPIProvider interface {
	OpenAPI() ([]byte, error)
}

// ErrNoOpenAPI is returned by DumpOpenAPI when no installed app provides an
// OpenAPI document.
var ErrNoOpenAPI = errors.New("tango: no installed app provides an OpenAPI document; add openapi.New to InstalledApps")

// DumpOpenAPI boots config's registry and returns the OpenAPI document of the
// first installed app that implements OpenAPIProvider. It is the convention
// behind the "-tango-openapi" flag.
func DumpOpenAPI(config Config) ([]byte, error) {
	registry, err := BuildRegistry(config)
	if err != nil {
		return nil, err
	}
	if err := registry.RunRegistration(); err != nil {
		return nil, err
	}
	for _, app := range config.InstalledApps {
		if provider, ok := app.(OpenAPIProvider); ok {
			return provider.OpenAPI()
		}
	}
	return nil, ErrNoOpenAPI
}

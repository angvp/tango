package cli

import (
	"fmt"
	"go/build"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/angvp/tango/internal/migrationsource"
	"github.com/angvp/tango/migration"
)

// builtEverywhere reports whether Go compiles 0001_<suffix>.go in every build.
// It asks about two platforms with nothing in common, because a file for one
// platform is left out of at least one of them.
func builtEverywhere(suffix string) bool {
	if strings.HasSuffix("_"+suffix, "_test") {
		return false
	}
	for _, platform := range [][2]string{{"plan9", "arm"}, {"windows", "amd64"}} {
		files := build.Default
		files.GOOS, files.GOARCH = platform[0], platform[1]
		files.OpenFile = func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("package migrations\n")), nil
		}
		if built, err := files.MatchFile("", "0001_"+suffix+".go"); err != nil || !built {
			return false
		}
	}
	return true
}

// makeDataMigration writes the file of `tango makemigrations --data app.name`.
// It does not need the project to compile, or its models.
func makeDataMigration(dir, target string, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return code
	}
	app, suffix, ok := strings.Cut(target, ".")
	if !ok || app == "" {
		return fail(2, fmt.Errorf("--data %q must be app.name, such as cart.merge_lines", target))
	}
	suffix, err := sanitizeMigrationName(suffix)
	if err != nil {
		return fail(2, err)
	}
	if !builtEverywhere(suffix) {
		return fail(2, fmt.Errorf("--data %q: Go builds a file whose name ends like that only in tests or on one platform; choose another name", target))
	}
	existing, err := migrationsource.Load(dir)
	if err != nil {
		return fail(1, err)
	}
	if err := migration.Validate(existing); err != nil {
		return fail(1, err)
	}
	var apps []string
	for _, m := range existing {
		if !slices.Contains(apps, m.App) {
			apps = append(apps, m.App)
		}
	}
	if !slices.Contains(apps, app) {
		slices.Sort(apps)
		return fail(1, fmt.Errorf("app %q has no migration yet, so it has no rows to change; apps with migrations: %s", app, strings.Join(apps, ", ")))
	}
	sequence, err := nextMigrationSequence(dir)
	if err != nil {
		return fail(1, err)
	}
	name, filename, err := explicitMigrationTarget(dir, sequence, suffix)
	if err != nil {
		return fail(1, err)
	}
	if err := migrationsource.WriteDataFile(filename, app, name); err != nil {
		return fail(1, err)
	}
	if err := migrationsource.RegenerateAggregate(dir); err != nil {
		return fail(1, err)
	}
	fmt.Fprintf(stdout, "created %s; write its function before you run tango migrate\n", filepath.ToSlash(filepath.Join("migrations", name+".go")))
	return 0
}

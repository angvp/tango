package migrationsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/angvp/tango/migration"
)

func hasRunData(m migration.Migration) bool {
	for _, step := range append(append([]migration.Step(nil), m.Up...), m.Down...) {
		if _, ok := step.(migration.RunData); ok {
			return true
		}
	}
	return false
}

// reference is how the aggregate names migration i of a file that has a data
// step.
func reference(file sourceFile, i int) string { return fmt.Sprintf("%s[%d]", file.variable, i) }

var referencePattern = regexp.MustCompile(`(?m)^\s*(\w+\[\d+\]),$`)

// RepairReferences regenerates the aggregate when the data migrations it
// refers to are not the ones on disk, because a file was renamed, renumbered
// or deleted. Until then the project does not compile, so nothing that runs
// it, such as reading its models, can go first.
func RepairReferences(dir string) error {
	content, err := os.ReadFile(filepath.Join(dir, "migrations", "migrations.go"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var written, wanted []string
	for _, match := range referencePattern.FindAllSubmatch(content, -1) {
		written = append(written, string(match[1]))
	}
	files, err := loadFiles(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		for i, m := range file.migrations {
			if hasRunData(m) {
				wanted = append(wanted, reference(file, i))
			}
		}
	}
	if slices.Equal(written, wanted) {
		return nil
	}
	return RegenerateAggregate(dir)
}

// WriteDataFile writes a migration of app with one RunData step, whose
// function fails until someone writes it.
func WriteDataFile(filename, app, name string) error {
	encoded, err := encodeMigrations([]migration.Migration{{App: app, Name: name, Up: []migration.Step{migration.RunData{}}}})
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(encoded)
	if err != nil {
		return err
	}
	variable := VarName(name)
	function := "m" + strings.TrimPrefix(variable, "M")
	source := fmt.Sprintf(dataFile, JSONPrefix+string(metadata), variable, app, name, function)
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(source); err != nil {
		_ = file.Close()
		_ = os.Remove(filename)
		return err
	}
	return file.Close()
}

const dataFile = `package migrations

import (
	"context"
	"database/sql"
	"errors"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
)

%[1]s
var %[2]s = []migration.Migration{
	{App: %[3]q, Name: %[4]q,
		Up: []migration.Step{migration.RunData{Run: %[5]s}},
		// To allow a rollback, set Reversible: true and, if there is something
		// to undo, Down: []migration.Step{migration.RunData{Run: ...}}.
	},
}

// %[5]s changes rows through tx, in SQL. Do not commit tx,
// change the schema or use your models here. If it returns an error, nothing
// is changed.
func %[5]s(ctx context.Context, tx *sql.Tx, dialect db.Dialect) error {
	return errors.New("%[5]s is not written yet")
}
`

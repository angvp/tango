// Package migrationsource reads and writes the Go files tango makemigrations
// generates: one migration per file, each carrying its steps twice, as a
// JSON header comment that tools read back and as a Go literal that the
// application compiles. Keeping both forms of a step here, beside each other,
// is what stops a step field from being written to one and forgotten in the
// other.
package migrationsource

import (
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"encoding/json"

	"github.com/angvp/tango/migration"
)

// JSONPrefix starts the header line that carries a file's migrations as JSON.
const JSONPrefix = "// tango:migration-json "

// Validate reports whether every step of migrations can be written, so a run
// that makes several files fails before any of them is on disk.
func Validate(migrations []migration.Migration) error {
	_, err := encodeMigrations(migrations)
	return err
}

// DecodeFile reads the migrations out of the content of one generated file,
// or none when the file has no header.
func DecodeFile(content []byte) ([]migration.Migration, error) {
	for _, line := range strings.Split(string(content), "\n") {
		if strings.HasPrefix(line, JSONPrefix) {
			return decodeMigrations([]byte(strings.TrimPrefix(line, JSONPrefix)))
		}
	}
	return nil, nil
}

// Load reads every generated migration file under dir/migrations, in file
// name order.
func Load(dir string) ([]migration.Migration, error) {
	loaded, err := loadFiles(dir)
	if err != nil {
		return nil, err
	}
	var migrations []migration.Migration
	for _, file := range loaded {
		migrations = append(migrations, file.migrations...)
	}
	return migrations, nil
}

// sourceFile is one generated file: its migrations and the Go variable that
// holds them.
type sourceFile struct {
	path       string
	variable   string
	migrations []migration.Migration
}

var variablePattern = regexp.MustCompile(`(?m)^var (\w+) = \[\]migration\.Migration\{`)

func loadFiles(dir string) ([]sourceFile, error) {
	files, err := filepath.Glob(filepath.Join(dir, "migrations", "*.go"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	var loaded []sourceFile
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		decoded, err := DecodeFile(content)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		read := sourceFile{path: file, migrations: decoded}
		if match := variablePattern.FindSubmatch(content); match != nil {
			read.variable = string(match[1])
		}
		loaded = append(loaded, read)
	}
	return loaded, nil
}

// WriteFile writes one generated migration file. Its Go variable is
// named after varName (unique per file, e.g. "M0001Auto"), never the shared
// "Migrations" name — every migration file lives in the same "migrations"
// package, so a shared name would redeclare across files as soon as a
// project has more than one migration. The single source of truth an app's
// main.go imports is migrations.go's "Migrations" slice, rebuilt by
// RegenerateAggregate after every write.
func WriteFile(filename string, varName string, migrations []migration.Migration) error {
	encoded, err := encodeMigrations(migrations)
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(encoded)
	if err != nil {
		return err
	}

	var builder strings.Builder
	builder.WriteString("package migrations\n\n")
	builder.WriteString("import \"github.com/angvp/tango/migration\"\n\n")
	builder.WriteString(JSONPrefix)
	builder.Write(metadata)
	builder.WriteString("\n")
	fmt.Fprintf(&builder, "var %s = []migration.Migration{\n", varName)
	for _, m := range migrations {
		writeMigrationLiteral(&builder, m)
	}
	builder.WriteString("}\n")

	formatted, err := format.Source([]byte(builder.String()))
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("migration file %q already exists; refusing to overwrite it", filename)
		}
		return err
	}
	if _, err := file.Write(formatted); err != nil {
		_ = file.Close()
		_ = os.Remove(filename)
		return err
	}
	return file.Close()
}

// VarName derives a unique, exported Go identifier for name (a
// migration file stem like "0001_auto"), in pure UpperCamelCase — never
// mixed with snake_case — so it reads as an ordinary Go export.
func VarName(name string) string {
	var builder strings.Builder
	builder.WriteByte('M')
	capitalizeNext := true
	for _, r := range name {
		if r == '_' {
			capitalizeNext = true
			continue
		}
		if capitalizeNext {
			builder.WriteRune(unicode.ToUpper(r))
			capitalizeNext = false
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

// RegenerateAggregate rewrites migrations/migrations.go's
// "Migrations" slice from every migration file currently on disk (via
// Load, which reads each file's JSON metadata comment). This is
// the one file an app's main.go actually imports; per-file variables exist
// only for human readability of the generated diff.
func RegenerateAggregate(dir string) error {
	files, err := loadFiles(dir)
	if err != nil {
		return err
	}

	var builder strings.Builder
	builder.WriteString("package migrations\n\n")
	builder.WriteString("import \"github.com/angvp/tango/migration\"\n\n")
	builder.WriteString("// Migrations is every migration in this project, in application order.\n")
	builder.WriteString("// It is regenerated by `tango makemigrations` — do not hand-edit it.\n")
	builder.WriteString("var Migrations = []migration.Migration{\n")
	for _, file := range files {
		for i, m := range file.migrations {
			if !hasRunData(m) {
				writeMigrationLiteral(&builder, m)
				continue
			}
			// A data step's function, and what was edited around it, exist
			// only in the file.
			if file.variable == "" {
				return fmt.Errorf("%s: no \"var ... = []migration.Migration{\" to refer to", file.path)
			}
			builder.WriteString(reference(file, i) + ",\n")
		}
	}
	builder.WriteString("}\n")

	formatted, err := format.Source([]byte(builder.String()))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "migrations", "migrations.go"), formatted, 0o644)
}

func writeMigrationLiteral(builder *strings.Builder, m migration.Migration) {
	fmt.Fprintf(builder, "{App: %q, Name: %q, Reversible: %t,\n", m.App, m.Name, m.Reversible)
	builder.WriteString("Up: []migration.Step{\n")
	for _, step := range m.Up {
		writeStepLiteral(builder, step)
	}
	builder.WriteString("},\nDown: []migration.Step{\n")
	for _, step := range m.Down {
		writeStepLiteral(builder, step)
	}
	builder.WriteString("},\n},\n")
}

func writeStepLiteral(builder *strings.Builder, step migration.Step) {
	switch s := step.(type) {
	case migration.CreateTable:
		fmt.Fprintf(builder, "migration.CreateTable{Table: %q, Columns: []migration.Column{", s.Table)
		for _, c := range s.Columns {
			// Elements of an already-typed []migration.Column slice omit the
			// redundant migration.Column prefix (gofmt/gopls's
			// simplifycompositelit convention).
			writeColumnFields(builder, c)
		}
		builder.WriteString("}},\n")
	case migration.DropTable:
		fmt.Fprintf(builder, "migration.DropTable{Table: %q},\n", s.Table)
	case migration.AddColumn:
		// Column is a single struct-typed field here, not a slice element,
		// so its type is not redundant and must stay.
		fmt.Fprintf(builder, "migration.AddColumn{Table: %q, Column: migration.Column", s.Table)
		writeColumnFields(builder, s.Column)
		builder.WriteString("},\n")
	case migration.DropColumn:
		fmt.Fprintf(builder, "migration.DropColumn{Table: %q, Column: %q},\n", s.Table, s.Column)
	case migration.AlterColumnUnique:
		fmt.Fprintf(builder, "migration.AlterColumnUnique{Table: %q, Column: %q, Unique: %t%s},\n", s.Table, s.Column, s.Unique, nameField(s.Name))
	case migration.CreateIndex:
		fmt.Fprintf(builder, "migration.CreateIndex{Table: %q, Column: %q%s},\n", s.Table, s.Column, nameField(s.Name))
	case migration.DropIndex:
		fmt.Fprintf(builder, "migration.DropIndex{Table: %q, Column: %q%s},\n", s.Table, s.Column, nameField(s.Name))
	case migration.RenameColumn:
		fmt.Fprintf(builder, "migration.RenameColumn{Table: %q, From: %q, To: %q},\n", s.Table, s.From, s.To)
	case migration.RenameTable:
		fmt.Fprintf(builder, "migration.RenameTable{From: %q, To: %q},\n", s.From, s.To)
	case migration.AlterColumnType:
		fmt.Fprintf(builder, "migration.AlterColumnType{Table: %q, Column: %q, From: %q", s.Table, s.Column, s.From)
		if s.FromLength != 0 {
			fmt.Fprintf(builder, ", FromLength: %d", s.FromLength)
		}
		fmt.Fprintf(builder, ", To: %q", s.To)
		if s.ToLength != 0 {
			fmt.Fprintf(builder, ", ToLength: %d", s.ToLength)
		}
		if s.Default != "" {
			fmt.Fprintf(builder, ", Default: %q", s.Default)
		}
		writeAlterTypeExactFields(builder, s)
		builder.WriteString("},\n")
	case migration.AlterColumnNotNull:
		fmt.Fprintf(builder, "migration.AlterColumnNotNull{Table: %q, Column: %q, NotNull: %t%s},\n", s.Table, s.Column, s.NotNull, defaultFields(s.DefaultKind, s.DefaultValue))
	case migration.AlterColumnDefault:
		fmt.Fprintf(builder, "migration.AlterColumnDefault{Table: %q, Column: %q%s},\n", s.Table, s.Column, defaultFields(s.DefaultKind, s.DefaultValue))
	case migration.RenameIndex:
		fmt.Fprintf(builder, "migration.RenameIndex{Table: %q, Column: %q, Unique: %t, From: %q, To: %q},\n", s.Table, s.Column, s.Unique, s.From, s.To)
	case migration.CreateCompositeIndex:
		fmt.Fprintf(builder, "migration.CreateCompositeIndex{Table: %q, Columns: %s%s%s},\n", s.Table, stringSlice(s.Columns), uniqueField(s.Unique), nameField(s.Name))
	case migration.DropCompositeIndex:
		fmt.Fprintf(builder, "migration.DropCompositeIndex{Table: %q, Columns: %s%s%s},\n", s.Table, stringSlice(s.Columns), uniqueField(s.Unique), nameField(s.Name))
	case migration.RenameCompositeIndex:
		fmt.Fprintf(builder, "migration.RenameCompositeIndex{Table: %q, Columns: %s%s, From: %q, To: %q},\n", s.Table, stringSlice(s.Columns), uniqueField(s.Unique), s.From, s.To)
	}
}

// stringSlice is a Go []string literal.
func stringSlice(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = fmt.Sprintf("%q", v)
	}
	return "[]string{" + strings.Join(quoted, ", ") + "}"
}

// uniqueField is ", Unique: true" for a unique index and nothing otherwise.
func uniqueField(unique bool) string {
	if !unique {
		return ""
	}
	return ", Unique: true"
}

// nameField is ", Name: ..." for an explicit index name and nothing otherwise.
func nameField(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(", Name: %q", name)
}

// defaultFields is the typed-default fields of a step, or nothing.
func defaultFields(kind, value string) string {
	if kind == "" && value == "" {
		return ""
	}
	return fmt.Sprintf(", DefaultKind: %q, DefaultValue: %q", kind, value)
}

// writeAlterTypeExactFields writes the exact-schema fields of an
// AlterColumnType that are set.
func writeAlterTypeExactFields(builder *strings.Builder, s migration.AlterColumnType) {
	if s.FromWidth != 0 {
		fmt.Fprintf(builder, ", FromWidth: %d", s.FromWidth)
	}
	if s.ToWidth != 0 {
		fmt.Fprintf(builder, ", ToWidth: %d", s.ToWidth)
	}
	if s.FromNaive {
		builder.WriteString(", FromNaive: true")
	}
	if s.ToNaive {
		builder.WriteString(", ToNaive: true")
	}
	if s.From == "decimal" || s.To == "decimal" {
		fmt.Fprintf(builder, ", FromPrecision: %d, FromScale: %d, ToPrecision: %d, ToScale: %d", s.FromPrecision, s.FromScale, s.ToPrecision, s.ToScale)
	}
	builder.WriteString(defaultFields(s.DefaultKind, s.DefaultValue))
}

// writeColumnFields writes a migration.Column literal's field list,
// including the surrounding braces, but never the "migration.Column" type
// prefix — callers add that prefix themselves when it isn't already
// supplied by an enclosing []migration.Column slice's element type.
func writeColumnFields(builder *strings.Builder, c migration.Column) {
	fmt.Fprintf(builder, "{Name: %q, Type: %q", c.Name, c.Type)
	if c.Length != 0 {
		fmt.Fprintf(builder, ", Length: %d", c.Length)
	}
	fmt.Fprintf(builder, ", PrimaryKey: %t, Unique: %t, Indexed: %t", c.PrimaryKey, c.Unique, c.Indexed)
	if c.References != "" {
		fmt.Fprintf(builder, ", References: %q", c.References)
	}
	if c.Default != "" {
		fmt.Fprintf(builder, ", Default: %q", c.Default)
	}
	writeExactColumnFields(builder, c)
	builder.WriteString("},")
}

// writeExactColumnFields writes the exact-schema fields of c that are set,
// so a column without them is written exactly as before they existed.
func writeExactColumnFields(builder *strings.Builder, c migration.Column) {
	if c.Type == "decimal" {
		fmt.Fprintf(builder, ", Precision: %d, Scale: %d", c.Precision, c.Scale)
	}
	if c.Width != 0 {
		fmt.Fprintf(builder, ", Width: %d", c.Width)
	}
	if c.Naive {
		builder.WriteString(", Naive: true")
	}
	if c.NotNull {
		builder.WriteString(", NotNull: true")
	}
	if c.DefaultKind != "" {
		fmt.Fprintf(builder, ", DefaultKind: %q, DefaultValue: %q", c.DefaultKind, c.DefaultValue)
	}
	if c.UniqueName != "" {
		fmt.Fprintf(builder, ", UniqueName: %q", c.UniqueName)
	}
	if c.IndexName != "" {
		fmt.Fprintf(builder, ", IndexName: %q", c.IndexName)
	}
}

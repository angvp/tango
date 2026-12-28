package migrationsource

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/migration"
)

func migrationsDir(t *testing.T) (dir string, path func(name string) string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func(name string) string { return filepath.Join(dir, "migrations", name) }
}

func createPosts() []migration.Migration {
	return []migration.Migration{{
		App: "blog", Name: "0001_auto", Reversible: true,
		Up:   []migration.Step{migration.CreateTable{Table: "post", Columns: []migration.Column{{Name: "id", Type: "integer", PrimaryKey: true}}}},
		Down: []migration.Step{migration.DropTable{Table: "post"}},
	}}
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAWrittenFileLoadsBackAndIsNeverOverwritten(t *testing.T) {
	dir, path := migrationsDir(t)
	want := createPosts()
	must(t, WriteFile(path("0001_auto.go"), VarName("0001_auto"), want))
	got, err := Load(dir)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %#v, %v; want %#v", got, err, want)
	}

	before := read(t, path("0001_auto.go"))
	err = WriteFile(path("0001_auto.go"), "M0001Auto", nil)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("a second write: %v, want a refusal", err)
	}
	if err := WriteDataFile(path("0001_auto.go"), "blog", "0001_auto"); err == nil {
		t.Fatal("a data migration overwrote an existing file")
	}
	if read(t, path("0001_auto.go")) != before {
		t.Fatal("a refused write changed the file")
	}
	if err := WriteFile(filepath.Join(dir, "missing", "x.go"), "X", nil); err == nil || strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a missing directory: %v, want its own error", err)
	}
}

func TestVarNameIsUpperCamelCase(t *testing.T) {
	for name, want := range map[string]string{"0001_auto": "M0001Auto", "0002_add_slug": "M0002AddSlug", "merge": "MMerge"} {
		if got := VarName(name); got != want {
			t.Errorf("VarName(%q) = %q, want %q", name, got, want)
		}
	}
}

// The aggregate copies a schema migration, but refers to a data migration,
// because its function lives only in the migration's own file.
func TestTheAggregateRefersToDataMigrationsAndFollowsARename(t *testing.T) {
	dir, path := migrationsDir(t)
	must(t, WriteFile(path("0001_auto.go"), "M0001Auto", createPosts()))
	must(t, WriteDataFile(path("0002_fill.go"), "blog", "0002_fill"))
	must(t, RegenerateAggregate(dir))
	aggregate := read(t, path("migrations.go"))
	if !strings.Contains(aggregate, `migration.CreateTable{Table: "post"`) || !strings.Contains(aggregate, "\tM0002Fill[0],\n") {
		t.Fatalf("aggregate = %s", aggregate)
	}

	must(t, os.WriteFile(path("migrations.go"), []byte(aggregate+"// untouched\n"), 0o644))
	must(t, RepairReferences(dir))
	if !strings.HasSuffix(read(t, path("migrations.go")), "// untouched\n") {
		t.Fatal("an aggregate with the right references was rewritten")
	}

	renamed := strings.NewReplacer("M0002Fill", "M0003Fill", "0002_fill", "0003_fill").Replace(read(t, path("0002_fill.go")))
	must(t, os.Remove(path("0002_fill.go")))
	must(t, os.WriteFile(path("0003_fill.go"), []byte(renamed), 0o644))
	must(t, RepairReferences(dir))
	if got := read(t, path("migrations.go")); !strings.Contains(got, "M0003Fill[0],") || strings.Contains(got, "M0002Fill") {
		t.Fatalf("after the rename, aggregate = %s", got)
	}
}

func TestRepairReferencesDoesNothingWithoutAnAggregate(t *testing.T) {
	dir, path := migrationsDir(t)
	must(t, WriteDataFile(path("0001_fill.go"), "blog", "0001_fill"))
	must(t, RepairReferences(dir))
	if _, err := os.Stat(path("migrations.go")); !os.IsNotExist(err) {
		t.Fatalf("an aggregate appeared: %v", err)
	}
}

func TestAFileThatCannotBeReadStopsEverythingAndIsNamed(t *testing.T) {
	for name, header := range map[string]string{
		"not JSON":                    `[{`,
		"an unknown step going up":    `[{"app":"blog","name":"x","up":[{"kind":"Teleport"}]}]`,
		"an unknown step coming down": `[{"app":"blog","name":"x","down":[{"kind":"Teleport"}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := migrationsDir(t)
			must(t, os.WriteFile(path("0001_bad.go"), []byte("package migrations\n\n"+JSONPrefix+header+"\n"), 0o644))
			must(t, os.WriteFile(path("migrations.go"), []byte("package migrations\n"), 0o644))
			_, loadErr := Load(dir)
			for what, err := range map[string]error{"Load": loadErr, "RegenerateAggregate": RegenerateAggregate(dir), "RepairReferences": RepairReferences(dir)} {
				if err == nil || !strings.Contains(err.Error(), "0001_bad.go") {
					t.Errorf("%s = %v, want an error naming the file", what, err)
				}
			}
			if got := read(t, path("migrations.go")); got != "package migrations\n" {
				t.Errorf("the aggregate was rewritten: %s", got)
			}
		})
	}
}

func TestADataMigrationWithoutItsVariableIsNamed(t *testing.T) {
	dir, path := migrationsDir(t)
	must(t, WriteDataFile(path("0001_fill.go"), "blog", "0001_fill"))
	must(t, os.WriteFile(path("0001_fill.go"), []byte(strings.Replace(read(t, path("0001_fill.go")), "var M0001Fill = ", "var M0001Fill, _ = 1, ", 1)), 0o644))
	if err := RegenerateAggregate(dir); err == nil || !strings.Contains(err.Error(), "0001_fill.go") {
		t.Fatalf("RegenerateAggregate = %v, want an error naming the file", err)
	}
}

// embeddedStep is a Step to the compiler, but not one a file can hold.
type embeddedStep struct{ migration.DropTable }

func TestAStepThatCannotBeWrittenIsRefusedBeforeAnyFile(t *testing.T) {
	_, path := migrationsDir(t)
	bad := []migration.Step{embeddedStep{}}
	for _, m := range []migration.Migration{{Up: bad}, {Down: bad}} {
		if err := Validate([]migration.Migration{m}); err == nil || !strings.Contains(err.Error(), "embeddedStep") {
			t.Errorf("Validate = %v, want an error naming the type", err)
		}
		if err := WriteFile(path("0001_x.go"), "M0001X", []migration.Migration{m}); err == nil {
			t.Error("WriteFile accepted it")
		}
		if _, err := os.Stat(path("0001_x.go")); !os.IsNotExist(err) {
			t.Errorf("a file was left behind: %v", err)
		}
	}
	must(t, Validate(createPosts()))
}

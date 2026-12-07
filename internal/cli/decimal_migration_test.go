package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/migration"
)

// TestMakeMigrationsWritesTheSizeOfADecimalColumn: without Precision and
// Scale in the Go literal, the written migration would fail validation (and a
// decimal column has no size to create).
func TestMakeMigrationsWritesTheSizeOfADecimalColumn(t *testing.T) {
	dir := t.TempDir()
	runner := dumpModelsRunner{models: []migration.Model{
		{App: "shop", Name: "product", Columns: []migration.Column{
			{Name: "id", Type: "integer", PrimaryKey: true},
			{Name: "price", Type: "decimal", Precision: 10, Scale: 2, NotNull: true, DefaultKind: "integer", DefaultValue: "0"},
			{Name: "rate", Type: "decimal", Precision: 5, Scale: 0},
		}},
	}}
	var stdout, stderr strings.Builder
	if code := Run(context.Background(), []string{"makemigrations"}, dir, &stdout, &stderr, runner); code != 0 {
		t.Fatalf("makemigrations: exit %d, stderr: %s", code, stderr.String())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "migrations", "0001_*.go"))
	if len(files) != 1 {
		t.Fatalf("files = %v", files)
	}
	content, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Precision: 10, Scale: 2`, `Precision: 5, Scale: 0`, `"Precision":10`, `"Scale":2`} {
		if !strings.Contains(string(content), want) {
			t.Errorf("migration file lacks %s:\n%s", want, content)
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"makemigrations"}, dir, &stdout, &stderr, runner); code != 0 {
		t.Fatalf("second makemigrations: exit %d, stderr: %s", code, stderr.String())
	}
	if again, _ := filepath.Glob(filepath.Join(dir, "migrations", "0002_*.go")); len(again) != 0 {
		t.Fatalf("second run wrote %v, want no change", again)
	}
}

func TestDecimalStepsUseAKindOlderReadersRefuse(t *testing.T) {
	steps := []migration.Step{
		migration.CreateTable{Table: "t", Columns: []migration.Column{{Name: "id", Type: "integer", PrimaryKey: true}, {Name: "p", Type: "decimal", Precision: 10, Scale: 2, NotNull: true}}},
		migration.AddColumn{Table: "t", Column: migration.Column{Name: "q", Type: "decimal", Precision: 5, Scale: 0}},
		migration.AlterColumnType{Table: "t", Column: "p", From: "decimal", FromPrecision: 10, FromScale: 2, To: "decimal", ToPrecision: 12, ToScale: 4, DefaultKind: "integer", DefaultValue: "0"},
		migration.CreateTable{Table: "plain", Columns: []migration.Column{{Name: "id", Type: "integer", PrimaryKey: true}}},
	}
	encoded, err := encodeSteps(steps)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"CreateTableDecimal", "AddColumnDecimal", "AlterColumnTypeDecimal", "CreateTable"}
	for i, e := range encoded {
		if e.Kind != want[i] {
			t.Errorf("step %d kind = %q, want %q", i, e.Kind, want[i])
		}
	}
	decoded, err := decodeSteps(encoded)
	if err != nil || !reflect.DeepEqual(decoded, steps) {
		t.Fatalf("round trip = %#v, %v", decoded, err)
	}
}

func TestMakeMigrationsWritesADecimalResizeWithItsSizes(t *testing.T) {
	dir := t.TempDir()
	column := func(p, s int) migration.Column {
		return migration.Column{Name: "price", Type: "decimal", Precision: p, Scale: s, NotNull: true, DefaultKind: "integer", DefaultValue: "0"}
	}
	model := func(p, s int) []migration.Model {
		return []migration.Model{{App: "shop", Name: "product", Columns: []migration.Column{{Name: "id", Type: "integer", PrimaryKey: true}, column(p, s)}}}
	}
	var stdout, stderr strings.Builder
	if code := Run(context.Background(), []string{"makemigrations"}, dir, &stdout, &stderr, dumpModelsRunner{models: model(10, 2)}); code != 0 {
		t.Fatalf("first: %s", stderr.String())
	}
	if code := Run(context.Background(), []string{"makemigrations"}, dir, &stdout, &stderr, dumpModelsRunner{models: model(8, 1)}); code != 0 {
		t.Fatalf("resize: %s", stderr.String())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "migrations", "0002_*.go"))
	if len(files) != 1 {
		t.Fatalf("files = %v", files)
	}
	content, _ := os.ReadFile(files[0])
	for _, want := range []string{"FromPrecision: 10, FromScale: 2, ToPrecision: 8, ToScale: 1", "FromPrecision: 8, FromScale: 1, ToPrecision: 10, ToScale: 2"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("resize migration lacks %s:\n%s", want, content)
		}
	}
	if code := Run(context.Background(), []string{"makemigrations"}, dir, &stdout, &stderr, dumpModelsRunner{models: model(8, 1)}); code != 0 {
		t.Fatalf("third: %s", stderr.String())
	}
	if again, _ := filepath.Glob(filepath.Join(dir, "migrations", "0003_*.go")); len(again) != 0 {
		t.Fatalf("a third run wrote %v, want no change", again)
	}
}

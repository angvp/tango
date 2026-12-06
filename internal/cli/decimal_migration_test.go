package cli

import (
	"context"
	"os"
	"path/filepath"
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

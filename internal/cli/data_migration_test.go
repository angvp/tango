package cli

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readMigration(t *testing.T, dir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "migrations", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestMakeDataMigration(t *testing.T) {
	dir := t.TempDir()
	if code, stderr := runMakeMigrations(t, dir, shopModels(false, false), "--name", "first"); code != 0 {
		t.Fatal(stderr)
	}
	var stdout, stderr strings.Builder
	if code := Run(context.Background(), []string{"makemigrations", "--data", "shop.Merge stock-lines"}, dir, &stdout, &stderr, nil); code != 0 {
		t.Fatal(stderr.String())
	}
	if !strings.Contains(stdout.String(), "created migrations/0002_merge_stock_lines.go") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	file := readMigration(t, dir, "0002_merge_stock_lines.go")
	for _, want := range []string{`App: "shop", Name: "0002_merge_stock_lines"`, "migration.RunData{Run: m0002MergeStockLines}", "is not written yet", `"kind":"RunData"`} {
		if !strings.Contains(file, want) {
			t.Errorf("the file lacks %q:\n%s", want, file)
		}
	}
	if aggregate := readMigration(t, dir, "migrations.go"); !strings.Contains(aggregate, "M0002MergeStockLines[0],") {
		t.Fatalf("the aggregate does not refer to the file:\n%s", aggregate)
	}

	// A hand-edited file, then a schema change and a run without one.
	edited := strings.Replace(file, `return errors.New("m0002MergeStockLines is not written yet")`, "return nil // mine", 1)
	if err := os.WriteFile(filepath.Join(dir, "migrations", "0002_merge_stock_lines.go"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stderr := runMakeMigrations(t, dir, shopModels(true, false), "--name", "drop", "--allow-drop", "shop.widget.stock"); code != 0 {
		t.Fatal(stderr)
	}
	if readMigration(t, dir, "0002_merge_stock_lines.go") != edited {
		t.Fatal("a later run changed the data migration")
	}
	if aggregate := readMigration(t, dir, "migrations.go"); !strings.Contains(aggregate, "M0002MergeStockLines[0],") || !strings.Contains(aggregate, "0003_drop") {
		t.Fatalf("aggregate:\n%s", aggregate)
	}
	before := migrationsDirContents(t, dir)
	if code, stderr := runMakeMigrations(t, dir, shopModels(true, false)); code != 0 || !maps.Equal(before, migrationsDirContents(t, dir)) {
		t.Fatalf("a run with no model change: %d %s", code, stderr)
	}
}

func TestARenumberedDataMigrationIsFoundAgain(t *testing.T) {
	dir := t.TempDir()
	if code, stderr := runMakeMigrations(t, dir, shopModels(false, false)); code != 0 {
		t.Fatal(stderr)
	}
	if code, stderr := runMakeMigrations(t, dir, nil, "--data", "shop.merge"); code != 0 {
		t.Fatal(stderr)
	}
	file := strings.NewReplacer("0002_merge", "0005_merge", "0002Merge", "0005Merge").Replace(readMigration(t, dir, "0002_merge.go"))
	if err := os.WriteFile(filepath.Join(dir, "migrations", "0005_merge.go"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "migrations", "0002_merge.go")); err != nil {
		t.Fatal(err)
	}
	if code, stderr := runMakeMigrations(t, dir, shopModels(false, false)); code != 0 {
		t.Fatal(stderr)
	}
	if aggregate := readMigration(t, dir, "migrations.go"); !strings.Contains(aggregate, "M0005Merge[0],") || strings.Contains(aggregate, "M0002Merge") {
		t.Fatalf("aggregate:\n%s", aggregate)
	}
}

func TestMakeDataMigrationRefusals(t *testing.T) {
	dir := t.TempDir()
	if code, stderr := runMakeMigrations(t, dir, shopModels(false, false)); code != 0 {
		t.Fatal(stderr)
	}
	before := migrationsDirContents(t, dir)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--data", "merge"}, "app.name"},
		{[]string{"--data", ""}, "app.name"},
		{[]string{"--data", "shop."}, "empty"},
		{[]string{"--data", "shop.a/b"}, "not allowed"},
		{[]string{"--data", "shop.backfill_test"}, "choose another name"},
		{[]string{"--data", "shop.test"}, "choose another name"},
		{[]string{"--data", "shop.fix_windows"}, "choose another name"},
		{[]string{"--data", "shop.linux_arm64"}, "choose another name"},
		{[]string{"--data", "cart.merge"}, "apps with migrations: shop"},
		{[]string{"--data", "shop.merge", "--name", "x"}, "no other flag"},
	} {
		var stderr strings.Builder
		code := Run(context.Background(), append([]string{"makemigrations"}, tt.args...), dir, io.Discard, &stderr, nil)
		assertRefusedAndUnchanged(t, dir, before, code, stderr.String(), tt.want)
	}
}

package tango_test

// Every example whose tests open their database through testdb (testdb.Open
// or testdb.Store) follows TANGO_TEST_DSN, so it must run on the PostgreSQL
// and MySQL legs too. The root package that runs every example is
// sqlite-only in scripts/dialect-manifest.txt, so scripts/example-tests.sh
// carries them; this test keeps check.sh and CI calling it on every leg.

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDialectAwareExamplesRunOnEveryLeg(t *testing.T) {
	script := readRepoFile(t, "scripts/example-tests.sh")
	listed := strings.Fields(script)
	for _, example := range dialectAwareExamples(t) {
		if !slices.Contains(listed, example) {
			t.Errorf("%s opens its test database through testdb but scripts/example-tests.sh does not run it", example)
		}
	}
	if !strings.Contains(readRepoFile(t, "scripts/check.sh"), "\nscripts/example-tests.sh\n") {
		t.Error("scripts/check.sh does not call scripts/example-tests.sh")
	}

	ci := readRepoFile(t, ".github/workflows/ci.yml")
	start := strings.Index(ci, "- name: go test dialect-aware examples")
	if start < 0 {
		t.Fatal("ci.yml has no \"go test dialect-aware examples\" step")
	}
	step := ci[start+1:]
	if end := strings.Index(step, "\n      - "); end >= 0 {
		step = step[:end]
	}
	if !strings.Contains(step, "run: scripts/example-tests.sh") {
		t.Errorf("the examples step does not run scripts/example-tests.sh:\n%s", step)
	}
	if strings.Contains(step, "if:") {
		t.Errorf("the examples step must run on every dialect leg, not under a condition:\n%s", step)
	}
}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// testdbOpeners are the testdb calls that open a test database on the
// dialect TANGO_TEST_DSN names. A test file that makes either is
// dialect-aware.
var testdbOpeners = []string{"testdb.Open(", "testdb.Store("}

// opensTestdb reports whether a test file's source opens its database
// through testdb.
func opensTestdb(source string) bool {
	return slices.ContainsFunc(testdbOpeners, func(call string) bool {
		return strings.Contains(source, call)
	})
}

// dialectAwareExamples lists each example module (as examples/<name>) with a
// test file that opens its database through testdb.
func dialectAwareExamples(t *testing.T) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir("examples", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if opensTestdb(string(content)) {
			module := filepath.ToSlash(filepath.Join("examples", strings.Split(filepath.ToSlash(path), "/")[1]))
			if !slices.Contains(found, module) {
				found = append(found, module)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk examples: %v", err)
	}
	if len(found) == 0 {
		t.Fatal("no example opens its test database through testdb; expected at least examples/api-with-admin")
	}
	return found
}

func TestOpensTestdbRecognisesEachOpener(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "testdb.Open", source: "sqlDB, dialect := testdb.Open(t)", want: true},
		{name: "testdb.Store", source: "store := testdb.Store(t)", want: true},
		{name: "other testdb helper only", source: `testdb.SQLiteOnly(t, "reason")`, want: false},
		{name: "a fixed SQLite database", source: `db.ParseDSN("sqlite://:memory:")`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := opensTestdb(tc.source); got != tc.want {
				t.Fatalf("opensTestdb(%q) = %v, want %v", tc.source, got, tc.want)
			}
		})
	}
}

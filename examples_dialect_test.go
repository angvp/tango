package tango_test

// The examples whose tests follow TANGO_TEST_DSN must run on the PostgreSQL
// and MySQL legs too. The root package that runs every example is sqlite-only
// in scripts/dialect-manifest.txt, so scripts/example-tests.sh carries them;
// this test keeps check.sh and CI calling it on every leg.

import (
	"os"
	"strings"
	"testing"
)

func TestDialectAwareExamplesRunOnEveryLeg(t *testing.T) {
	script := readRepoFile(t, "scripts/example-tests.sh")
	if !strings.Contains(script, "examples/api-with-admin") {
		t.Error("scripts/example-tests.sh does not run examples/api-with-admin")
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

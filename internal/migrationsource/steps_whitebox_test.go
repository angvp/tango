package migrationsource

import (
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/migration"
)

// TestCompositeStepKindsAreNewKindsAnOlderReaderRefusesByName pins the header
// vocabulary: the three composite steps are kinds of their own, never a V2
// suffix on an older kind, so a reader that predates them fails with
// "unknown migration step kind" instead of reading half a step.
func TestCompositeStepKindsAreNewKindsAnOlderReaderRefusesByName(t *testing.T) {
	for _, step := range []migration.Step{
		migration.CreateCompositeIndex{Table: "t", Columns: []string{"a", "b"}},
		migration.DropCompositeIndex{Table: "t", Columns: []string{"a", "b"}},
		migration.RenameCompositeIndex{Table: "t", Columns: []string{"a", "b"}, From: "x", To: "y"},
	} {
		encoded, err := encodeSteps([]migration.Step{step})
		if err != nil {
			t.Fatal(err)
		}
		kind := encoded[0].Kind
		if !isNewStepKind(kind) || strings.HasSuffix(kind, v2Suffix) {
			t.Fatalf("kind %q must be a new kind without a %s suffix", kind, v2Suffix)
		}
	}
	if _, err := decodeStep(encodedStep{Kind: "CreateTupleIndex"}); err == nil || !strings.Contains(err.Error(), "unknown migration step kind") {
		t.Fatalf("decode of a kind no reader knows = %v, want the unknown-kind refusal", err)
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

func TestAlterColumnTypeLengthsSurviveTheHeaderAndTheLiteral(t *testing.T) {
	step := migration.AlterColumnType{Table: "headline", Column: "title", From: "varchar", FromLength: 100, To: "text"}
	encoded, err := encodeSteps([]migration.Step{step})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeSteps(encoded)
	if err != nil || decoded[0] != step {
		t.Fatalf("decoded = %#v, %v; want %#v", decoded, err, step)
	}
	var literal strings.Builder
	writeStepLiteral(&literal, step)
	if want := `migration.AlterColumnType{Table: "headline", Column: "title", From: "varchar", FromLength: 100, To: "text"},`; !strings.Contains(literal.String(), want) {
		t.Fatalf("literal = %s, want %s", literal.String(), want)
	}
	var plain strings.Builder
	writeStepLiteral(&plain, migration.AlterColumnType{Table: "t", Column: "c", From: "integer", To: "real"})
	if strings.Contains(plain.String(), "Length") {
		t.Fatalf("a step without lengths must not mention them: %s", plain.String())
	}
}

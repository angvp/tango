package migrationsource

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/angvp/tango/migration"
)

// fill sets every field of v to a value that is not the zero value, so a
// writer that leaves a field out cannot hide behind a zero.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i))
		}
	case reflect.String:
		v.SetString("x_" + strings.ToLower(v.Type().Name()))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	}
}

// filledStep is a step of type t with every field set. Fields that only
// matter for one column type are made to matter.
func filledStep(t reflect.Type) migration.Step {
	v := reflect.New(t).Elem()
	fill(v)
	setIfPresent := func(v reflect.Value, field, value string) {
		if f := v.FieldByName(field); f.IsValid() && f.Kind() == reflect.String {
			f.SetString(value)
		}
	}
	// Precision and scale are written for a decimal column only.
	setIfPresent(v, "From", "decimal")
	setIfPresent(v, "To", "decimal")
	if columns := v.FieldByName("Columns"); columns.IsValid() && columns.Type() == reflect.TypeOf([]migration.Column(nil)) {
		setIfPresent(columns.Index(0), "Type", "decimal")
	}
	if column := v.FieldByName("Column"); column.IsValid() && column.Kind() == reflect.Struct {
		setIfPresent(column, "Type", "decimal")
	}
	return v.Interface().(migration.Step)
}

// allStepTypes is every step the migration package defines. A new step type
// must be added here, and the test below then holds its literal to the same
// standard as the others.
var allStepTypes = []reflect.Type{
	reflect.TypeOf(migration.CreateTable{}),
	reflect.TypeOf(migration.DropTable{}),
	reflect.TypeOf(migration.AddColumn{}),
	reflect.TypeOf(migration.DropColumn{}),
	reflect.TypeOf(migration.AlterColumnUnique{}),
	reflect.TypeOf(migration.CreateIndex{}),
	reflect.TypeOf(migration.DropIndex{}),
	reflect.TypeOf(migration.RenameColumn{}),
	reflect.TypeOf(migration.RenameTable{}),
	reflect.TypeOf(migration.AlterColumnType{}),
	reflect.TypeOf(migration.AlterColumnNotNull{}),
	reflect.TypeOf(migration.AlterColumnDefault{}),
	reflect.TypeOf(migration.RenameIndex{}),
	reflect.TypeOf(migration.CreateCompositeIndex{}),
	reflect.TypeOf(migration.DropCompositeIndex{}),
	reflect.TypeOf(migration.RenameCompositeIndex{}),
}

// fieldNames lists every field name of v, descending into the structs and
// slices of structs it holds.
func fieldNames(v reflect.Value, prefix string, into *[]string) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			name := v.Type().Field(i).Name
			*into = append(*into, prefix+name)
			fieldNames(v.Field(i), prefix+name+".", into)
		}
	case reflect.Slice:
		if v.Len() > 0 && v.Index(0).Kind() == reflect.Struct {
			fieldNames(v.Index(0), prefix, into)
		}
	}
}

// TestEveryFieldOfEveryStepIsWrittenToTheGoLiteral is the check the decimal
// precision bug lacked: a step with every field set must name every field in
// its literal. A field added to a step and not to the writer fails here, by
// name, instead of being dropped from the generated file.
func TestEveryFieldOfEveryStepIsWrittenToTheGoLiteral(t *testing.T) {
	for _, stepType := range allStepTypes {
		t.Run(stepType.Name(), func(t *testing.T) {
			step := filledStep(stepType)
			var literal strings.Builder
			writeStepLiteral(&literal, step)
			var names []string
			fieldNames(reflect.ValueOf(step), "", &names)
			for _, name := range names {
				leaf := name[strings.LastIndex(name, ".")+1:]
				if !strings.Contains(literal.String(), leaf+":") {
					t.Errorf("%s: the literal never writes %s:\n%s", stepType.Name(), leaf, literal.String())
				}
			}
		})
	}
}

// TestEveryFieldOfEveryStepSurvivesTheJSONHeader is the same standard for the
// other form of a step, the header the next makemigrations run reads back.
func TestEveryFieldOfEveryStepSurvivesTheJSONHeader(t *testing.T) {
	for _, stepType := range allStepTypes {
		t.Run(stepType.Name(), func(t *testing.T) {
			step := filledStep(stepType)
			encoded, err := encodeSteps([]migration.Step{step})
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeSteps(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded[0], step) {
				t.Fatalf("%s lost a field in the header:\n got %#v\nwant %#v", stepType.Name(), decoded[0], step)
			}
		})
	}
}

// TestAllStepTypesListsEveryStepTheMigrationPackageDefines reads the
// package's own source, so a step added there and missing from allStepTypes
// fails here instead of escaping the two tests above.
func TestAllStepTypesListsEveryStepTheMigrationPackageDefines(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "../../migration/steps.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, stepType := range allStepTypes {
		listed[stepType.Name()] = true
	}
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			if _, isStruct := typeSpec.Type.(*ast.StructType); !isStruct {
				continue
			}
			name := typeSpec.Name.Name
			if name == "Column" || name == "Migration" { // parts of a step, not steps
				continue
			}
			if !listed[name] {
				t.Errorf("migration.%s is defined in steps.go and missing from allStepTypes", name)
			}
		}
	}
}

package admin

import (
	"reflect"
	"testing"
)

type namedKey int32

func TestParseRowKeyAcceptsOnlyTheTextTheAdminEmits(t *testing.T) {
	cases := []struct {
		name  string
		typ   reflect.Type
		raw   string
		typed any
		canon any
	}{
		{"int64", reflect.TypeFor[int64](), "42", int64(42), int64(42)},
		{"int64 negative", reflect.TypeFor[int64](), "-7", int64(-7), int64(-7)},
		{"int8 top", reflect.TypeFor[int8](), "127", int8(127), int64(127)},
		{"int8 bottom", reflect.TypeFor[int8](), "-128", int8(-128), int64(-128)},
		{"int", reflect.TypeFor[int](), "9", int(9), int64(9)},
		{"uint32", reflect.TypeFor[uint32](), "7", uint32(7), uint64(7)},
		{"uint64 at the signed limit", reflect.TypeFor[uint64](), "9223372036854775807", uint64(9223372036854775807), uint64(9223372036854775807)},
		{"named int32", reflect.TypeFor[namedKey](), "5", namedKey(5), int64(5)},
		{"string", reflect.TypeFor[string](), "abc", "abc", "abc"},
		{"string with a space", reflect.TypeFor[string](), "a b", "a b", "a b"},
		{"string that looks like a number", reflect.TypeFor[string](), "007", "007", "007"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, ok := parseRowKey(tc.typ, tc.raw)
			if !ok {
				t.Fatalf("parseRowKey(%s, %q) refused a canonical key", tc.typ, tc.raw)
			}
			if got := key.typed(); got != tc.typed || reflect.TypeOf(got) != tc.typ {
				t.Errorf("typed() = %#v (%T), want %#v of the field's own type %s", got, got, tc.typed, tc.typ)
			}
			if got := key.canon(); got != tc.canon {
				t.Errorf("canon() = %#v, want %#v", got, tc.canon)
			}
			if got := key.reflected(); got.Type() != tc.typ || got.Interface() != tc.typed {
				t.Errorf("reflected() = %v of type %s, want %#v of type %s", got, got.Type(), tc.typed, tc.typ)
			}
			if got := key.text(); got != tc.raw {
				t.Errorf("text() = %q, want %q: the text must round-trip", got, tc.raw)
			}
		})
	}
}

func TestParseRowKeyRefusesAnythingElse(t *testing.T) {
	cases := []struct {
		name string
		typ  reflect.Type
		raw  string
	}{
		{"int empty", reflect.TypeFor[int64](), ""},
		{"int word", reflect.TypeFor[int64](), "abc"},
		{"int leading zeros", reflect.TypeFor[int64](), "007"},
		{"int plus sign", reflect.TypeFor[int64](), "+7"},
		{"int negative zero", reflect.TypeFor[int64](), "-0"},
		{"int surrounding space", reflect.TypeFor[int64](), " 7"},
		{"int trailing space", reflect.TypeFor[int64](), "7 "},
		{"int fraction", reflect.TypeFor[int64](), "1.5"},
		{"int hex", reflect.TypeFor[int64](), "0x10"},
		{"int exponent", reflect.TypeFor[int64](), "1e3"},
		{"int past 64 bits", reflect.TypeFor[int64](), "9223372036854775808"},
		{"int8 past its width", reflect.TypeFor[int8](), "128"},
		{"int8 below its width", reflect.TypeFor[int8](), "-129"},
		{"uint negative", reflect.TypeFor[uint32](), "-1"},
		{"uint plus sign", reflect.TypeFor[uint32](), "+7"},
		{"uint leading zeros", reflect.TypeFor[uint32](), "07"},
		{"uint past its width", reflect.TypeFor[uint32](), "4294967296"},
		{"uint64 past the signed limit", reflect.TypeFor[uint64](), "9223372036854775808"},
		{"string empty", reflect.TypeFor[string](), ""},
		{"float", reflect.TypeFor[float64](), "1"},
		{"bool", reflect.TypeFor[bool](), "true"},
		{"struct", reflect.TypeFor[struct{}](), "x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if key, ok := parseRowKey(tc.typ, tc.raw); ok {
				t.Fatalf("parseRowKey(%s, %q) accepted %+v, want a refusal", tc.typ, tc.raw, key)
			}
		})
	}
}

// TestRowKeysOfDifferentWidthsCompareEqual is what lets bulk delete tell
// whether the rows the database returned are the keys that were asked for.
func TestRowKeysOfDifferentWidthsCompareEqual(t *testing.T) {
	narrow, _ := parseRowKey(reflect.TypeFor[int8](), "5")
	wide, _ := parseRowKey(reflect.TypeFor[int64](), "5")
	if narrow.canon() != wide.canon() {
		t.Fatalf("canon of int8 5 = %#v, of int64 5 = %#v, want them equal", narrow.canon(), wide.canon())
	}
	unsigned, _ := parseRowKey(reflect.TypeFor[uint16](), "5")
	if unsigned.canon() == wide.canon() {
		t.Fatal("an unsigned key compared equal to a signed one; their canonical types must differ")
	}
}

func TestRowKeyOfReadsAFieldValue(t *testing.T) {
	cases := []struct {
		name  string
		value any
		canon any
		text  string
	}{
		{"int8", int8(5), int64(5), "5"},
		{"int64", int64(-3), int64(-3), "-3"},
		{"uint16", uint16(9), uint64(9), "9"},
		{"string", "ab c", "ab c", "ab c"},
		{"named int32", namedKey(11), int64(11), "11"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, ok := rowKeyOf(reflect.ValueOf(tc.value))
			if !ok {
				t.Fatalf("rowKeyOf(%#v) refused a supported kind", tc.value)
			}
			if key.canon() != tc.canon || key.text() != tc.text {
				t.Errorf("canon() = %#v, text() = %q; want %#v, %q", key.canon(), key.text(), tc.canon, tc.text)
			}
			if again, ok := parseRowKey(reflect.TypeOf(tc.value), key.text()); !ok || again.canon() != key.canon() {
				t.Errorf("the text %q of %#v does not parse back to the same key", key.text(), tc.value)
			}
		})
	}
	if _, ok := rowKeyOf(reflect.ValueOf(1.5)); ok {
		t.Error("rowKeyOf accepted a float")
	}
}

package admin

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
)

// rowKey is the primary key of one row as the admin handles it: a string or an
// integer, held with the exact Go type of the field it belongs to.
//
// A key has exactly one text form, the one text reports and the admin writes
// into every URL, form value and filter. parseRowKey accepts that form and
// nothing else: no sign on an unsigned key, no "+7" or "007", no empty
// string, no value outside the field's width. Text that is not a key is
// refused rather than normalized, so the same text never names a row in one
// place and nothing in another.
type rowKey struct {
	value reflect.Value
}

// parseRowKey parses raw as a key of Go type typ. It reports false for a
// type that cannot be a key and for any text that is not the canonical form
// of a key of that type.
func parseRowKey(typ reflect.Type, raw string) (rowKey, bool) {
	value := reflect.New(typ).Elem()
	switch typ.Kind() {
	case reflect.String:
		if raw == "" {
			return rowKey{}, false
		}
		value.SetString(raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || strconv.FormatInt(n, 10) != raw || value.OverflowInt(n) {
			return rowKey{}, false
		}
		value.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		// A key above the largest signed 64-bit value cannot be stored by the
		// databases tanGO supports, so it never names a row.
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != raw || n > math.MaxInt64 || value.OverflowUint(n) {
			return rowKey{}, false
		}
		value.SetUint(n)
	default:
		return rowKey{}, false
	}
	return rowKey{value: value}, true
}

// rowKeyOf is the key held by value, a primary key field read from a row. It
// reports false for a kind that cannot be a key.
func rowKeyOf(value reflect.Value) (rowKey, bool) {
	switch value.Kind() {
	case reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rowKey{value: value}, true
	}
	return rowKey{}, false
}

// typed is the key with the Go type of its field, what the store expects.
func (k rowKey) typed() any { return k.value.Interface() }

// reflected is typed as a reflect.Value, for building a slice of keys.
func (k rowKey) reflected() reflect.Value { return k.value }

// canon is the key in a form comparable across field widths: an int64, a
// uint64 or a string.
func (k rowKey) canon() any {
	switch k.value.Kind() {
	case reflect.String:
		return k.value.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return k.value.Int()
	default:
		return k.value.Uint()
	}
}

// text is the canonical text of the key: what parseRowKey accepts back.
func (k rowKey) text() string {
	switch k.value.Kind() {
	case reflect.String:
		return k.value.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.value.Int(), 10)
	default:
		return strconv.FormatUint(k.value.Uint(), 10)
	}
}

// rowKeyText is the canonical text of the primary key field value, as the
// admin writes it into a URL, a form value or a filter. A kind that cannot be
// a key is shown as fmt shows it.
func rowKeyText(value reflect.Value) string {
	if key, ok := rowKeyOf(value); ok {
		return key.text()
	}
	return fmt.Sprint(value.Interface())
}

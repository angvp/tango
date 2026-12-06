package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"
)

var decimalType = reflect.TypeOf(Decimal{})

// ErrInvalidDecimal is returned for text that is not a plain decimal number,
// for a value with more than 18 digits, and for an operation that cannot
// keep a value exact.
var ErrInvalidDecimal = errors.New("tango: invalid decimal")

const (
	// MaxDecimalPrecision is the most digits a Decimal, and a decimal column,
	// holds. Eighteen digits always fit the int64 a Decimal keeps its digits
	// in.
	MaxDecimalPrecision = 18
	maxUnscaled         = 999_999_999_999_999_999
)

// Decimal is an exact fixed-point number: a whole number of digits (Unscaled)
// and how many of them follow the decimal point (Scale), so 12.30 is 1230
// with scale 2. It holds at most 18 digits and never touches a float. Fields
// are unexported, so every Decimal is valid.
//
// The zero value is the number 0 with scale 0, not "unset": a Decimal has no
// NULL form, and an unset money field is 0.
//
// Two Decimals with different scales and the same value (1.5 and 1.50) are
// not == to each other; compare them with Cmp or Equal.
type Decimal struct {
	unscaled int64
	scale    uint8
}

// NewDecimal returns unscaled digits with scale of them after the point, so
// NewDecimal(1234, 2) is 12.34. It returns ErrInvalidDecimal when scale is
// outside 0 through 18 or unscaled has more than 18 digits.
func NewDecimal(unscaled int64, scale int) (Decimal, error) {
	if scale < 0 || scale > MaxDecimalPrecision {
		return Decimal{}, fmt.Errorf("%w: scale %d is outside 0 through %d", ErrInvalidDecimal, scale, MaxDecimalPrecision)
	}
	if unscaled > maxUnscaled || unscaled < -maxUnscaled {
		return Decimal{}, fmt.Errorf("%w: more than %d digits", ErrInvalidDecimal, MaxDecimalPrecision)
	}
	return Decimal{unscaled: unscaled, scale: uint8(scale)}, nil
}

// MustDecimal parses text for literals and tests. It panics on invalid text.
func MustDecimal(text string) Decimal {
	d, err := ParseDecimal(text)
	if err != nil {
		panic(err)
	}
	return d
}

// ParseDecimal parses an optional sign, digits, and optionally a point
// followed by digits: "12", "-0.05", "12.30". The scale is the number of
// digits after the point, so "12.30" keeps its trailing zero. It rejects an
// exponent, spaces, a thousands separator, a bare "." and more than 18
// digits.
func ParseDecimal(text string) (Decimal, error) {
	rest := text
	negative := false
	if strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "+") {
		negative = rest[0] == '-'
		rest = rest[1:]
	}
	whole, fraction, hasPoint := strings.Cut(rest, ".")
	if whole == "" && fraction == "" || (hasPoint && fraction == "") || !onlyDigits(whole) || !onlyDigits(fraction) {
		return Decimal{}, fmt.Errorf("%w: %q is not a number", ErrInvalidDecimal, truncateForError(text))
	}
	digits := strings.TrimLeft(whole+fraction, "0")
	if len(digits) > MaxDecimalPrecision {
		return Decimal{}, fmt.Errorf("%w: %q has more than %d digits", ErrInvalidDecimal, truncateForError(text), MaxDecimalPrecision)
	}
	if len(fraction) > MaxDecimalPrecision {
		return Decimal{}, fmt.Errorf("%w: %q has more than %d decimal places", ErrInvalidDecimal, truncateForError(text), MaxDecimalPrecision)
	}
	var unscaled int64
	if digits != "" {
		unscaled, _ = strconv.ParseInt(digits, 10, 64)
	}
	if negative {
		unscaled = -unscaled
	}
	return Decimal{unscaled: unscaled, scale: uint8(len(fraction))}, nil
}

func onlyDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func truncateForError(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// Unscaled returns the digits as a whole number: 1234 for 12.34.
func (d Decimal) Unscaled() int64 { return d.unscaled }

// Scale returns how many digits follow the decimal point.
func (d Decimal) Scale() int { return int(d.scale) }

// Sign returns -1, 0 or 1.
func (d Decimal) Sign() int {
	switch {
	case d.unscaled < 0:
		return -1
	case d.unscaled > 0:
		return 1
	}
	return 0
}

// IsZero reports whether the value is 0, at any scale.
func (d Decimal) IsZero() bool { return d.unscaled == 0 }

// String returns the number with exactly Scale digits after the point, "12.30"
// for 1230 at scale 2 and "-0.05" for -5 at scale 2.
func (d Decimal) String() string {
	digits := strconv.FormatInt(d.unscaled, 10)
	sign := ""
	if d.unscaled < 0 {
		sign, digits = "-", digits[1:]
	}
	if d.scale == 0 {
		return sign + digits
	}
	if len(digits) <= int(d.scale) {
		digits = strings.Repeat("0", int(d.scale)-len(digits)+1) + digits
	}
	cut := len(digits) - int(d.scale)
	return sign + digits[:cut] + "." + digits[cut:]
}

// Cmp compares the values, whatever their scales, and returns -1, 0 or 1.
func (d Decimal) Cmp(other Decimal) int {
	scale := d.scale
	if other.scale > scale {
		scale = other.scale
	}
	return d.at(scale).Cmp(other.at(scale))
}

// Equal reports whether the values are the same, whatever their scales.
func (d Decimal) Equal(other Decimal) bool { return d.Cmp(other) == 0 }

// at returns d's digits as a big integer at a scale not smaller than its own.
func (d Decimal) at(scale uint8) *big.Int {
	n := big.NewInt(d.unscaled)
	return n.Mul(n, pow10(int(scale-d.scale)))
}

func pow10(n int) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil) }

// Neg returns -d.
func (d Decimal) Neg() Decimal { return Decimal{unscaled: -d.unscaled, scale: d.scale} }

// Add returns d + other at the larger of the two scales. It returns
// ErrInvalidDecimal when the sum has more than 18 digits.
func (d Decimal) Add(other Decimal) (Decimal, error) { return combine(d, other, 1) }

// Sub returns d - other at the larger of the two scales. It returns
// ErrInvalidDecimal when the result has more than 18 digits.
func (d Decimal) Sub(other Decimal) (Decimal, error) { return combine(d, other, -1) }

func combine(a, b Decimal, sign int64) (Decimal, error) {
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	left, right := a.at(scale), b.at(scale)
	if sign < 0 {
		left.Sub(left, right)
	} else {
		left.Add(left, right)
	}
	return fromBig(left, int(scale))
}

// MulInt returns d * n at d's scale, or ErrInvalidDecimal when the product has
// more than 18 digits. For a percentage or a tax rate, multiply by the whole
// number and Round.
func (d Decimal) MulInt(n int64) (Decimal, error) {
	product := big.NewInt(d.unscaled)
	product.Mul(product, big.NewInt(n))
	return fromBig(product, int(d.scale))
}

func fromBig(n *big.Int, scale int) (Decimal, error) {
	limit := big.NewInt(maxUnscaled)
	if n.CmpAbs(limit) > 0 {
		return Decimal{}, fmt.Errorf("%w: result has more than %d digits", ErrInvalidDecimal, MaxDecimalPrecision)
	}
	return Decimal{unscaled: n.Int64(), scale: uint8(scale)}, nil
}

// Rescale returns d at the given scale. Raising the scale only appends zeros.
// Lowering it succeeds only when every dropped digit is 0, and otherwise
// returns ErrInvalidDecimal, because dropping a digit is a rounding choice:
// use Round for that.
func (d Decimal) Rescale(scale int) (Decimal, error) {
	if scale < 0 || scale > MaxDecimalPrecision {
		return Decimal{}, fmt.Errorf("%w: scale %d is outside 0 through %d", ErrInvalidDecimal, scale, MaxDecimalPrecision)
	}
	switch {
	case scale == int(d.scale):
		return d, nil
	case scale > int(d.scale):
		n := big.NewInt(d.unscaled)
		n.Mul(n, pow10(scale-int(d.scale)))
		return fromBig(n, scale)
	}
	divisor := pow10(int(d.scale) - scale)
	quotient, remainder := new(big.Int).QuoRem(big.NewInt(d.unscaled), divisor, new(big.Int))
	if remainder.Sign() != 0 {
		return Decimal{}, fmt.Errorf("%w: %s has more than %d decimal places", ErrInvalidDecimal, d, scale)
	}
	return fromBig(quotient, scale)
}

// Round returns d at the given scale, rounding half away from zero (2.345 at
// scale 2 is 2.35, and -2.345 is -2.35).
func (d Decimal) Round(scale int) (Decimal, error) {
	if scale < 0 || scale > MaxDecimalPrecision {
		return Decimal{}, fmt.Errorf("%w: scale %d is outside 0 through %d", ErrInvalidDecimal, scale, MaxDecimalPrecision)
	}
	if scale >= int(d.scale) {
		return d.Rescale(scale)
	}
	divisor := pow10(int(d.scale) - scale)
	quotient, remainder := new(big.Int).QuoRem(big.NewInt(d.unscaled), divisor, new(big.Int))
	twice := new(big.Int).Mul(new(big.Int).Abs(remainder), big.NewInt(2))
	if twice.Cmp(divisor) >= 0 {
		quotient.Add(quotient, big.NewInt(int64(d.Sign())))
	}
	return fromBig(quotient, scale)
}

// Value implements driver.Valuer. The number is bound as its exact decimal
// text, which every dialect stores in a NUMERIC or DECIMAL column.
func (d Decimal) Value() (driver.Value, error) { return d.String(), nil }

// Scan implements sql.Scanner. It reads NULL as 0, an integer, decimal text
// from PostgreSQL and MySQL, and the float that SQLite hands back for a
// NUMERIC column (read through its shortest decimal text, so a value written
// as 12.3 reads back as 12.3). It never does float arithmetic.
func (d *Decimal) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*d = Decimal{}
		return nil
	case int64:
		parsed, err := NewDecimal(v, 0)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	case float64:
		return d.scanText(strconv.FormatFloat(v, 'f', -1, 64))
	case string:
		return d.scanText(v)
	case []byte:
		return d.scanText(string(v))
	}
	return fmt.Errorf("%w: cannot scan %T", ErrInvalidDecimal, src)
}

func (d *Decimal) scanText(text string) error {
	parsed, err := ParseDecimal(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MarshalJSON writes the number as a JSON string, "12.30", so no consumer
// reads it as a float.
func (d Decimal) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON reads a JSON string or a bare JSON number, by its text and
// never through a float. null leaves the value 0.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "null" {
		*d = Decimal{}
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(data, &text); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidDecimal, err)
		}
	}
	return d.scanText(text)
}

// MarshalText and UnmarshalText let a Decimal be a form value, a query
// parameter or a map key.
func (d Decimal) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func (d *Decimal) UnmarshalText(text []byte) error { return d.scanText(string(text)) }

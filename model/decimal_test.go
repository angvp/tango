package model_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/angvp/tango/model"
)

func TestParseDecimalRoundTripsTheText(t *testing.T) {
	for _, text := range []string{"0", "12", "-12", "12.30", "-0.05", "0.00", "999999999999999999", "0.999999999999999999", "-123456789.123456789"} {
		d, err := model.ParseDecimal(text)
		if err != nil || d.String() != text {
			t.Errorf("ParseDecimal(%q) = %q, %v", text, d, err)
		}
	}
	d, _ := model.ParseDecimal("+7.5")
	if d.String() != "7.5" || d.Scale() != 1 || d.Unscaled() != 75 {
		t.Errorf("+7.5 = %s scale %d unscaled %d", d, d.Scale(), d.Unscaled())
	}
	if d, _ := model.ParseDecimal("-0"); d.String() != "0" {
		t.Errorf("-0 = %q, want 0", d)
	}
	if d, _ := model.ParseDecimal("007.50"); d.String() != "7.50" {
		t.Errorf("007.50 = %q", d)
	}
}

func TestParseDecimalRefusesAnythingButPlainNumbers(t *testing.T) {
	for _, text := range []string{"", ".", "-", "1.", "1e3", "1,000", " 1", "1 ", "0x10", "NaN", "Inf", "--1", "1.2.3", "1234567890123456789", "0.0000000000000000001", "١٢"} {
		if _, err := model.ParseDecimal(text); !errors.Is(err, model.ErrInvalidDecimal) {
			t.Errorf("ParseDecimal(%q) err = %v, want ErrInvalidDecimal", text, err)
		}
	}
}

func TestNewDecimalChecksScaleAndDigits(t *testing.T) {
	if d, err := model.NewDecimal(1234, 2); err != nil || d.String() != "12.34" {
		t.Errorf("NewDecimal = %v, %v", d, err)
	}
	for _, c := range []struct {
		n     int64
		scale int
	}{{1, -1}, {1, 19}, {1_000_000_000_000_000_000, 0}, {-1_000_000_000_000_000_000, 0}} {
		if _, err := model.NewDecimal(c.n, c.scale); !errors.Is(err, model.ErrInvalidDecimal) {
			t.Errorf("NewDecimal(%d, %d) err = %v", c.n, c.scale, err)
		}
	}
}

func TestCmpAndEqualIgnoreScale(t *testing.T) {
	a, b, c := model.MustDecimal("1.5"), model.MustDecimal("1.50"), model.MustDecimal("1.51")
	if a == b {
		t.Error("1.5 == 1.50 compares scale; == is not the value comparison")
	}
	if !a.Equal(b) || a.Cmp(b) != 0 || a.Cmp(c) != -1 || c.Cmp(a) != 1 {
		t.Error("Cmp and Equal must compare values")
	}
	if model.MustDecimal("-1").Cmp(model.MustDecimal("0.001")) != -1 || model.MustDecimal("999999999999999999").Cmp(model.MustDecimal("0.000000000000000001")) != 1 {
		t.Error("Cmp across scales and signs")
	}
}

func TestAddSubMulKeepEveryDigit(t *testing.T) {
	sum, err := model.MustDecimal("0.1").Add(model.MustDecimal("0.2"))
	if err != nil || sum.String() != "0.3" {
		t.Errorf("0.1 + 0.2 = %v, %v", sum, err)
	}
	sum, _ = model.MustDecimal("10.5").Add(model.MustDecimal("0.255"))
	if sum.String() != "10.755" {
		t.Errorf("10.5 + 0.255 = %s", sum)
	}
	diff, _ := model.MustDecimal("1").Sub(model.MustDecimal("2.25"))
	if diff.String() != "-1.25" {
		t.Errorf("1 - 2.25 = %s", diff)
	}
	product, _ := model.MustDecimal("19.99").MulInt(3)
	if product.String() != "59.97" {
		t.Errorf("19.99 * 3 = %s", product)
	}
	if _, err := model.MustDecimal("999999999999999999").Add(model.MustDecimal("1")); !errors.Is(err, model.ErrInvalidDecimal) {
		t.Errorf("overflow err = %v", err)
	}
	if _, err := model.MustDecimal("999999999999999999").MulInt(10); !errors.Is(err, model.ErrInvalidDecimal) {
		t.Errorf("overflow product err = %v", err)
	}
}

func TestRescaleIsExactAndRoundIsHalfAwayFromZero(t *testing.T) {
	if d, err := model.MustDecimal("1.5").Rescale(3); err != nil || d.String() != "1.500" {
		t.Errorf("Rescale up = %v, %v", d, err)
	}
	if d, err := model.MustDecimal("1.500").Rescale(1); err != nil || d.String() != "1.5" {
		t.Errorf("Rescale down of zeros = %v, %v", d, err)
	}
	if _, err := model.MustDecimal("1.55").Rescale(1); !errors.Is(err, model.ErrInvalidDecimal) {
		t.Errorf("Rescale dropping a digit err = %v", err)
	}
	for _, c := range [][3]string{{"2.345", "2", "2.35"}, {"-2.345", "2", "-2.35"}, {"2.344", "2", "2.34"}, {"0.5", "0", "1"}, {"-0.5", "0", "-1"}, {"0.49", "0", "0"}, {"1.2", "3", "1.200"}} {
		scale := int(c[1][0] - '0')
		got, err := model.MustDecimal(c[0]).Round(scale)
		if err != nil || got.String() != c[2] {
			t.Errorf("Round(%s, %d) = %v, %v; want %s", c[0], scale, got, err, c[2])
		}
	}
}

func TestScanReadsWhatEachDriverReturns(t *testing.T) {
	a, b := 0.1, 0.2
	cases := []struct {
		src  any
		want string
	}{{nil, "0"}, {int64(12), "12"}, {"12.30", "12.30"}, {[]byte("-0.05"), "-0.05"}, {12.3, "12.3"}, {float64(12), "12"}, {float64(a) + float64(b), "0.30000000000000004"}}
	for _, c := range cases {
		var d model.Decimal
		if err := d.Scan(c.src); err != nil || d.String() != c.want {
			t.Errorf("Scan(%#v) = %q, %v; want %s", c.src, d, err, c.want)
		}
	}
	var d model.Decimal
	for _, bad := range []any{true, "abc", []byte("1e5")} {
		if err := d.Scan(bad); !errors.Is(err, model.ErrInvalidDecimal) {
			t.Errorf("Scan(%#v) err = %v", bad, err)
		}
	}
}

func TestValueIsTheExactText(t *testing.T) {
	v, err := model.MustDecimal("12.30").Value()
	if err != nil || v != "12.30" {
		t.Errorf("Value = %v, %v", v, err)
	}
}

func TestJSONUsesStringsAndNeverFloats(t *testing.T) {
	out, _ := json.Marshal(struct{ P model.Decimal }{model.MustDecimal("12.30")})
	if string(out) != `{"P":"12.30"}` {
		t.Errorf("marshal = %s", out)
	}
	for in, want := range map[string]string{`{"P":"12.30"}`: "12.30", `{"P":12.3}`: "12.3", `{"P":-5}`: "-5", `{"P":null}`: "0"} {
		var v struct{ P model.Decimal }
		if err := json.Unmarshal([]byte(in), &v); err != nil || v.P.String() != want {
			t.Errorf("unmarshal %s = %s, %v; want %s", in, v.P, err, want)
		}
	}
	for _, in := range []string{`{"P":"abc"}`, `{"P":1e3}`, `{"P":true}`, `{"P":"1234567890123456789"}`, `{"P":[]}`} {
		var v struct{ P model.Decimal }
		if err := json.Unmarshal([]byte(in), &v); err == nil {
			t.Errorf("unmarshal %s succeeded", in)
		}
	}
}

func TestTextRoundTrip(t *testing.T) {
	text, _ := model.MustDecimal("3.10").MarshalText()
	var d model.Decimal
	if err := d.UnmarshalText(text); err != nil || d.String() != "3.10" {
		t.Errorf("text round trip = %v, %v", d, err)
	}
}

func TestErrorsDoNotEchoLongInput(t *testing.T) {
	_, err := model.ParseDecimal(strings.Repeat("9", 200) + "x")
	if err == nil || len(err.Error()) > 200 {
		t.Errorf("error = %v", err)
	}
}

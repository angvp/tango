package input

import (
	"errors"
	"math"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/model"
)

type paging struct {
	Page int `query:"page" check:"min=1"`
}

type everything struct {
	ID    int64         `path:"id"`
	Text  string        `query:"text"`
	Yes   bool          `query:"yes"`
	Small int8          `query:"small"`
	Count uint16        `query:"count"`
	Rate  float64       `query:"rate"`
	At    time.Time     `query:"at"`
	Day   model.Date    `query:"day"`
	Price model.Decimal `query:"price" check:"min=0.50,max=9.99"`
	Maybe *bool         `query:"maybe"`
	Kinds []string      `query:"kind" check:"max=2,oneof=a b"`
	Need  string        `query:"need,required"`
	Named string        `query:""`
	Body  string        `json:"body"`
	paging
}

func apply[T any](t *testing.T, in *T, path map[string]string, query string) error {
	t.Helper()
	plan, err := For(reflect.TypeFor[T]())
	if err != nil {
		t.Fatal(err)
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	return plan.Apply(reflect.ValueOf(in).Elem(), path, values)
}

func TestApplyFillsEveryType(t *testing.T) {
	in := everything{Text: "from the body", ID: 9, Body: "kept"}
	err := apply(t, &in, map[string]string{"id": "7"},
		"yes=true&small=-128&count=65535&rate=1.5&at=2026-01-31T15:04:05Z&day=2026-01-31&price=2.50&maybe=false&kind=a&kind=b&need=x&named=n&page=2")
	if err != nil {
		t.Fatal(err)
	}
	if in.ID != 7 || in.Text != "" || in.Body != "kept" || !in.Yes || in.Small != -128 || in.Count != 65535 || in.Rate != 1.5 ||
		in.At.Year() != 2026 || in.Day.Day() != 31 || in.Price.String() != "2.50" || in.Maybe == nil || *in.Maybe ||
		!reflect.DeepEqual(in.Kinds, []string{"a", "b"}) || in.Need != "x" || in.Named != "n" || in.Page != 2 {
		t.Fatalf("in = %+v", in)
	}
}

func TestApplyRefusals(t *testing.T) {
	ok := map[string]string{"id": "7"}
	tests := []struct {
		name, query string
		path        map[string]string
		want        map[string]string // field to message
		kind        any
	}{
		{"path does not parse", "need=x", map[string]string{"id": "x"}, nil, new(*PathError)},
		{"path overflows", "need=x", map[string]string{"id": "9223372036854775808"}, nil, new(*PathError)},
		{"path is empty", "need=x", map[string]string{"id": ""}, nil, new(*PathError)},
		{"required and absent", "", ok, map[string]string{"need": "is required"}, new(*QueryError)},
		{"required and empty", "need=", ok, map[string]string{"need": "is required"}, new(*QueryError)},
		{"every bad value at once", "need=x&small=128&count=-1&yes=maybe&rate=NaN&at=today&day=2026-02-30&price=1e3", ok, map[string]string{
			"small": "must be a whole number in range",
			"count": "must be a whole number, 0 or more, in range",
			"yes":   "must be true or false",
			"rate":  "must be a number",
			"at":    "must be a date and time such as 2026-01-31T15:04:05Z",
			"day":   "must be a date such as 2026-01-31",
			"price": "must be a decimal number",
		}, new(*QueryError)},
		{"infinity", "need=x&rate=Inf", ok, map[string]string{"rate": "must be a number"}, new(*QueryError)},
		{"a zero that was sent is checked", "need=x&page=0", ok, map[string]string{"page": "must be at least 1"}, new(*CheckError)},
		{"decimal bounds", "need=x&price=10", ok, map[string]string{"price": "must be at most 9.99"}, new(*CheckError)},
		{"list items", "need=x&kind=a&kind=c", ok, map[string]string{"kind": "must be one of: a, b"}, new(*CheckError)},
		{"list size", "need=x&kind=a&kind=a&kind=b", ok, map[string]string{"kind": "must have at most 2 items"}, new(*CheckError)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in everything
			err := apply(t, &in, tt.path, tt.query)
			if !errors.As(err, tt.kind) {
				t.Fatalf("err = %T %v", err, err)
			}
			var got map[string]string
			switch err := err.(type) {
			case *QueryError:
				got = err.Fields
			case *CheckError:
				got = err.Fields
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("fields = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAnAbsentOrEmptyParameterIsNotChecked(t *testing.T) {
	for _, query := range []string{"need=x", "need=x&page=&price=&kind="} {
		var in everything
		if err := apply(t, &in, map[string]string{"id": "1"}, query); err != nil {
			t.Fatalf("%q: %v", query, err)
		}
	}
}

type line struct {
	Qty  int    `json:"quantity" check:"min=1,max=5"`
	Note string `json:"note" check:"max=3"`
	Skip string `query:"skip" check:"required"` // deep down, query means nothing
}

type order struct {
	Email  string          `json:"email" check:"required,email"`
	Kind   int             `json:"kind" check:"oneof=1 2"`
	Rate   float32         `json:"rate" check:"max=1.5"`
	Units  uint            `json:"units" check:"min=2"`
	Tags   []string        `json:"tags" check:"required"`
	Ratio  *float64        `json:"ratio" check:"min=0"`
	Agreed *bool           `json:"agreed" check:"required"`
	Day    model.Date      `json:"day" check:"required"`
	Lines  []line          `json:"lines"`
	ByName map[string]line `json:"by_name"`
	Next   *order          `json:"next"`
}

func validOrder() order {
	yes := false
	return order{
		Email: "a@b.co", Kind: 1, Rate: 1, Units: 2, Tags: []string{"x"}, Agreed: &yes, Day: model.MustDate(2026, time.January, 1),
		Lines: []line{{Qty: 1, Note: "ñañ", Skip: "s"}},
	}
}

func TestBodyChecks(t *testing.T) {
	low := -0.1
	tests := []struct {
		name   string
		change func(*order)
		want   map[string]string
	}{
		{"valid", func(*order) {}, nil},
		{"empty text", func(o *order) { o.Email = "" }, map[string]string{"email": "is required"}},
		{"named address", func(o *order) { o.Email = "A <a@b.co>" }, map[string]string{"email": "must be an email address"}},
		{"address with a line break", func(o *order) { o.Email = "a@b.co\r\n" }, map[string]string{"email": "must be an email address"}},
		{"integer choice", func(o *order) { o.Kind = 3 }, map[string]string{"kind": "must be one of: 1, 2"}},
		{"float", func(o *order) { o.Rate = 1.6 }, map[string]string{"rate": "must be at most 1.5"}},
		{"unsigned", func(o *order) { o.Units = 1 }, map[string]string{"units": "must be at least 2"}},
		{"empty list", func(o *order) { o.Tags = []string{} }, map[string]string{"tags": "is required"}},
		{"pointer that was sent", func(o *order) { o.Ratio = &low }, map[string]string{"ratio": "must be at least 0"}},
		{"pointer that was not sent", func(o *order) { o.Agreed = nil }, map[string]string{"agreed": "is required"}},
		{"no date", func(o *order) { o.Day = model.Date{} }, map[string]string{"day": "is required"}},
		{"nested, all at once", func(o *order) {
			o.Lines = append(o.Lines, line{Qty: 6, Note: "ñañá"})
			o.ByName = map[string]line{"k": {Skip: "s"}}
			next := validOrder()
			next.Kind = 9
			o.Next = &next
		}, map[string]string{
			"lines[1].quantity": "must be at most 5", "lines[1].note": "must have at most 3 characters", "lines[1].Skip": "is required",
			"by_name[k].quantity": "must be at least 1", "next.kind": "must be one of: 1, 2",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validOrder()
			tt.change(&in)
			err := apply(t, &in, nil, "")
			if tt.want == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var failed *CheckError
			if !errors.As(err, &failed) || !reflect.DeepEqual(failed.Fields, tt.want) {
				t.Fatalf("err = %v, want %v", failed, tt.want)
			}
		})
	}
}

func TestProblemsAreBounded(t *testing.T) {
	in := validOrder()
	in.Lines = make([]line, 5000)
	var failed *CheckError
	if err := apply(t, &in, nil, ""); !errors.As(err, &failed) || len(failed.Fields) > maxProblems+2 {
		t.Fatalf("%d problems", len(failed.Fields))
	}
}

func TestWrongTagsAreRefused(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{struct {
			A int `check:"min=1,min=2"`
		}{}, "given twice"},
		{struct {
			A int `check:"even"`
		}{}, "unknown check rule"},
		{struct {
			A int `check:""`
		}{}, "unknown check rule"},
		{struct {
			A int `check:"required"`
		}{}, "use a pointer"},
		{struct {
			A bool `check:"required"`
		}{}, "use a pointer"},
		{struct {
			A int `check:"min"`
		}{}, "a value goes with"},
		{struct {
			A string `check:"required=1"`
		}{}, "a value goes with"},
		{struct {
			A int `check:"min=1.5"`
		}{}, "not a bound"},
		{struct {
			A string `check:"max=-1"`
		}{}, "not a bound"},
		{struct {
			A bool `check:"max=1"`
		}{}, "not a bound"},
		{struct {
			A float64 `check:"max=NaN"`
		}{}, "not a bound"},
		{struct {
			A int `check:"min=5,max=4"`
		}{}, "is over"},
		{struct {
			A int `check:"email"`
		}{}, "does not fit"},
		{struct {
			A float64 `check:"oneof=1"`
		}{}, "does not fit"},
		{struct {
			A int `check:"oneof=a"`
		}{}, "not an integer"},
		{struct {
			A string `check:"oneof="`
		}{}, "needs values"},
		{struct {
			A string `json:"-" check:"max=1"`
		}{}, "no request can fill"},
		{struct {
			B []struct {
				A int `check:"even"`
			}
		}{}, "unknown check rule"},
		{struct {
			A string `json:"a" query:"a"`
		}{}, "cannot have a json name"},
		{struct {
			A string `path:"a" query:"a"`
		}{}, "no query tag"},
		{struct {
			A string `path:""`
		}{}, "needs a name"},
		{struct {
			A []string `path:"a"`
		}{}, "cannot be read"},
		{struct {
			A map[string]string `query:"a"`
		}{}, "cannot be read"},
		{struct {
			A struct{ B int } `query:"a"`
		}{}, "cannot be read"},
		{struct {
			A []byte `query:"a"`
		}{}, "cannot be read"},
		{struct {
			A, B string `query:"a"`
		}{}, "already the name"},
		{struct {
			a string `query:"a"`
		}{}, "exported"},
		{struct{ *paging }{}, "not a pointer"},
	}
	for _, tt := range tests {
		if _, err := For(reflect.TypeOf(tt.in)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%T: err = %v, want %q", tt.in, err, tt.want)
		}
	}
}

func TestOtherLibrariesTagsAreIgnored(t *testing.T) {
	in := struct {
		A string `json:"a" validate:"required,uuid4"`
	}{}
	if err := apply(t, &in, nil, ""); err != nil {
		t.Fatal(err)
	}
}

func TestHasBody(t *testing.T) {
	tests := []struct {
		in   any
		want bool
	}{
		{struct{}{}, false},
		{struct{ A string }{}, true},
		{struct {
			A string `query:"a"`
		}{}, false},
		{struct{ paging }{}, false},
		{struct {
			paging
			B string
		}{}, true},
		{[]string{}, true},
		{map[string]int{}, true},
		{time.Time{}, true},
	}
	for _, tt := range tests {
		plan, err := For(reflect.TypeOf(tt.in))
		if err != nil || plan.HasBody != tt.want {
			t.Errorf("%T: HasBody = %v, %v", tt.in, plan, err)
		}
	}
}

func TestAPathNameThePatternLacks(t *testing.T) {
	in := struct {
		ID int `path:"id"`
	}{}
	if err := apply(t, &in, map[string]string{"other": "1"}, ""); err == nil || !strings.Contains(err.Error(), "no {id}") {
		t.Fatal(err)
	}
}

func TestPlaceholders(t *testing.T) {
	got := Placeholders("/a/{id}/b/{code:[0-9]{3}}/*")
	if !reflect.DeepEqual(got, []string{"id", "code", "*"}) {
		t.Fatal(got)
	}
}

func FuzzQueryNumbers(f *testing.F) {
	for _, seed := range []string{"1", "-1", "NaN", "0x1p-2", "1_000", "+Inf"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		in := struct {
			N float64 `query:"n" check:"min=0,max=10"`
		}{}
		plan, _ := For(reflect.TypeOf(in))
		err := plan.Apply(reflect.ValueOf(&in).Elem(), nil, url.Values{"n": {text}})
		if err == nil && !(in.N >= 0 && in.N <= 10) || math.IsNaN(in.N) && err == nil {
			t.Fatalf("%q passed as %v", text, in.N)
		}
	})
}

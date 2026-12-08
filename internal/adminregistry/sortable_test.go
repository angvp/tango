package adminregistry

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/model"
)

type SortTestAuthor struct {
	ID int64 `tango:"pk"`
}

type SortTestBook struct {
	ID        int64 `tango:"pk"`
	Title     string
	Year      int
	Price     float64
	Cost      model.Decimal `tango:"decimal=10:2"`
	InStock   bool
	Published time.Time
	Tags      string `tango:"json"`
	AuthorID  int64  `tango:"fk=SortTestAuthor"`
}

var sortTestDisplay = []string{"Title", "Year", "Price", "Cost", "InStock", "Published", "Tags", "AuthorID", "Badge"}

func sortTestOptions(sortable ...string) Options {
	return Options{
		ListDisplay: sortTestDisplay,
		Display:     map[string]DisplayFunc{"Badge": func(context.Context, any) Display { return Display{} }},
		Labels:      map[string]string{"Badge": "Badge"},
		Sortable:    sortable,
	}
}

func TestRegisterAcceptsScalarSortableColumns(t *testing.T) {
	r := newTestRegistry(t)
	if err := r.Register(SortTestAuthor{}, Options{}); err != nil {
		t.Fatalf("Register(author) error = %v", err)
	}
	err := r.Register(SortTestBook{}, sortTestOptions("Title", "Year", "Price", "Cost", "InStock", "Published"))
	if err != nil {
		t.Fatalf("Register() error = %v, want nil", err)
	}
}

func TestRegisterAcceptsSortableFieldWithDisplay(t *testing.T) {
	r := newTestRegistry(t)
	if err := r.Register(SortTestAuthor{}, Options{}); err != nil {
		t.Fatalf("Register(author) error = %v", err)
	}
	opts := sortTestOptions("Price")
	opts.Display["Price"] = func(context.Context, any) Display { return Display{Text: "$"} }
	if err := r.Register(SortTestBook{}, opts); err != nil {
		t.Fatalf("Register() error = %v, want nil: a Display-rewritten field sorts by its stored value", err)
	}
}

func TestRegisterRejectsInvalidSortable(t *testing.T) {
	cases := []struct {
		name     string
		sortable []string
		want     string
	}{
		{name: "unknown field", sortable: []string{"Missing"}, want: `Sortable references unknown field "Missing" on SortTestBook`},
		{name: "synthetic column", sortable: []string{"Badge"}, want: `Sortable column "Badge" on SortTestBook is a Display column with no field to sort by`},
		{name: "foreign key", sortable: []string{"AuthorID"}, want: `Sortable field "AuthorID" on SortTestBook is a foreign key`},
		{name: "JSON field", sortable: []string{"Tags"}, want: `Sortable field "Tags" on SortTestBook is a JSON field`},
		{name: "duplicate", sortable: []string{"Title", "Title"}, want: `Sortable lists "Title" more than once on SortTestBook`},
		{name: "not displayed", sortable: []string{"ID"}, want: `Sortable field "ID" on SortTestBook is not in ListDisplay`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRegistry(t)
			if err := r.Register(SortTestAuthor{}, Options{}); err != nil {
				t.Fatalf("Register(author) error = %v", err)
			}
			err := r.Register(SortTestBook{}, sortTestOptions(tc.sortable...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Register() error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

package tango_test

import (
	"testing"

	"github.com/angvp/tango"
)

func TestPaginateClampingAndWindow(t *testing.T) {
	// Empty total still yields 1 page.
	empty := tango.Paginate(5, 10, 0)
	if empty.Page != 1 || empty.TotalPages != 1 || empty.Offset != 0 || empty.HasPrev || empty.HasNext {
		t.Fatalf("empty = %+v", empty)
	}

	// Out-of-range page clamps to TotalPages.
	clamped := tango.Paginate(99, 10, 55)
	if clamped.Page != 6 || clamped.TotalPages != 6 || clamped.Offset != 50 || clamped.Limit != 10 || !clamped.HasPrev || clamped.PrevPage != 5 || clamped.HasNext {
		t.Fatalf("clamped = %+v", clamped)
	}

	// Page < 1 clamps to 1.
	low := tango.Paginate(0, 10, 55)
	if low.Page != 1 || low.Offset != 0 || low.HasPrev || !low.HasNext || low.NextPage != 2 {
		t.Fatalf("low = %+v", low)
	}

	// Middle page of 20 pages: 1 ... 8 9 [10] 11 12 ... 20
	mid := tango.Paginate(10, 10, 200)
	want := []tango.PageLink{
		{Number: 1},
		{Ellipsis: true},
		{Number: 8},
		{Number: 9},
		{Number: 10, Current: true},
		{Number: 11},
		{Number: 12},
		{Ellipsis: true},
		{Number: 20},
	}
	if len(mid.Links) != len(want) {
		t.Fatalf("Links len = %d (%+v), want %d (%+v)", len(mid.Links), mid.Links, len(want), want)
	}
	for i := range want {
		if mid.Links[i] != want[i] {
			t.Fatalf("Links[%d] = %+v, want %+v", i, mid.Links[i], want[i])
		}
	}
}

func TestPaginatePanicsOnNonPositivePerPage(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on perPage <= 0")
		}
	}()
	tango.Paginate(1, 0, 10)
}

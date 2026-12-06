package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/model"
)

type aggEvent struct {
	ID   int `tango:"pk"`
	Name string
}

type aggOrder struct {
	ID        int `tango:"pk"`
	EventID   int `tango:"fk=aggEvent"`
	Quantity  int
	Price     float64
	Status    string
	DeletedAt time.Time `tango:"deleted"`
}

func seedOrders(t *testing.T) (*db.Store, model.ModelMeta) {
	t.Helper()
	sqlDB, dialect, registry := openTables(t, aggEvent{}, aggOrder{})
	store := db.NewStore(sqlDB, dialect)
	store.UseModels(registry)
	ctx := context.Background()
	for _, name := range []string{"A", "B", "C"} {
		e := aggEvent{Name: name}
		if err := store.Create(ctx, metaFor(t, registry, aggEvent{}), &e); err != nil {
			t.Fatal(err)
		}
	}
	meta := metaFor(t, registry, aggOrder{})
	for _, o := range []aggOrder{
		{EventID: 1, Quantity: 2, Status: "paid"}, {EventID: 1, Quantity: 3, Status: "paid"},
		{EventID: 1, Quantity: 4, Status: "hold"}, {EventID: 2, Quantity: 5, Status: "paid"},
		{EventID: 2, Quantity: 7, Status: "paid", DeletedAt: someDay},
	} {
		o := o
		if err := store.Create(ctx, meta, &o); err != nil {
			t.Fatal(err)
		}
	}
	return store, meta
}

func TestSumAddsALiveIntegerColumn(t *testing.T) {
	store, meta := seedOrders(t)
	ctx := context.Background()
	got, err := store.Sum(ctx, meta, "Quantity", db.Query{Where: []db.Condition{{Field: "Status", Op: db.OpEq, Value: "paid"}}})
	if err != nil || got != 10 { // 2+3+5; the deleted 7 is left out
		t.Errorf("Sum = %d, %v; want 10", got, err)
	}
	got, err = store.Sum(ctx, meta, "Quantity", db.Query{Where: []db.Condition{{Field: "EventID", Op: db.OpEq, Value: 3}}})
	if err != nil || got != 0 {
		t.Errorf("Sum over no rows = %d, %v; want 0", got, err)
	}
	got, err = store.Sum(ctx, meta, "Quantity", db.Query{Deleted: db.IncludeDeleted})
	if err != nil || got != 21 {
		t.Errorf("Sum including deleted = %d, %v; want 21", got, err)
	}
}

func TestGroupByCountsAndSumsPerKey(t *testing.T) {
	store, meta := seedOrders(t)
	groups, err := store.GroupBy(context.Background(), meta, "EventID", "Quantity", db.Query{Where: []db.Condition{{Field: "Status", Op: db.OpEq, Value: "paid"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []db.Group{{Key: 1, Count: 2, Sum: 5}, {Key: 2, Count: 1, Sum: 5}}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v", groups)
	}
	for i, g := range groups {
		if g.Key != want[i].Key || g.Count != want[i].Count || g.Sum != want[i].Sum {
			t.Errorf("group %d = %+v, want %+v", i, g, want[i])
		}
	}
}

func TestGroupByWithoutASumFieldOnlyCounts(t *testing.T) {
	store, meta := seedOrders(t)
	groups, err := store.GroupBy(context.Background(), meta, "Status", "", db.Query{})
	if err != nil || len(groups) != 2 || groups[0].Key != "hold" || groups[0].Count != 1 || groups[1].Key != "paid" || groups[1].Count != 3 {
		t.Errorf("groups = %+v, err = %v", groups, err)
	}
}

func TestAggregatesRefuseUnsuitableFields(t *testing.T) {
	store, meta := seedOrders(t)
	ctx := context.Background()
	for _, field := range []string{"Price", "Status", "Nope"} {
		if _, err := store.Sum(ctx, meta, field, db.Query{}); !errors.Is(err, db.ErrInvalidQuery) {
			t.Errorf("Sum(%q) err = %v, want ErrInvalidQuery", field, err)
		}
	}
	if _, err := store.GroupBy(ctx, meta, "Nope", "", db.Query{}); !errors.Is(err, db.ErrInvalidQuery) {
		t.Errorf("GroupBy bad group err = %v", err)
	}
	if _, err := store.GroupBy(ctx, meta, "EventID", "Price", db.Query{}); !errors.Is(err, db.ErrInvalidQuery) {
		t.Errorf("GroupBy float sum err = %v", err)
	}
	if _, err := store.Sum(ctx, meta, "Quantity", db.Query{Where: []db.Condition{{Field: "Nope", Op: db.OpEq, Value: 1}}}); err == nil {
		t.Error("an unknown Where field must fail")
	}
}

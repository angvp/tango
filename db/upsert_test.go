package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

// cartLine has one composite unique key: a cart holds a book once.
type cartLine struct {
	ID        int64 `tango:"pk"`
	CartID    int64
	BookID    int64
	Quantity  int64
	Note      string    `tango:"varchar=8"`
	CreatedAt time.Time `tango:"created"`
	UpdatedAt time.Time `tango:"updated"`
}

// isbnBook has two unique keys besides its primary key.
type isbnBook struct {
	ID    int64  `tango:"pk"`
	ISBN  string `tango:"varchar=13,unique"`
	Slug  string `tango:"varchar=20,unique"`
	Title string
}

// counterRow has no unique key besides its primary key.
type counterRow struct {
	ID   int64 `tango:"pk"`
	Hits int64
}

// skuItem has one single-column unique key.
type skuItem struct {
	ID    int64  `tango:"pk"`
	SKU   string `tango:"varchar=10,unique"`
	Price int64
}

func upsertStore(t *testing.T, clock *ticker) (*db.Store, map[string]model.ModelMeta) {
	store, metas, _ := upsertStoreOn(t, clock)
	return store, metas
}

func upsertStoreOn(t *testing.T, clock *ticker) (*db.Store, map[string]model.ModelMeta, db.Dialect) {
	t.Helper()
	registry := model.NewRegistry()
	if err := registry.Register(cartLine{}, model.Unique("CartID", "BookID")); err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{isbnBook{}, skuItem{}, counterRow{}} {
		if err := registry.Register(value); err != nil {
			t.Fatal(err)
		}
	}
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, registry.All())
	store := db.NewStore(sqlDB, dialect)
	store.UseClock(clock.read)
	return store, map[string]model.ModelMeta{
		"cart":    metaFor(t, registry, cartLine{}),
		"isbn":    metaFor(t, registry, isbnBook{}),
		"sku":     metaFor(t, registry, skuItem{}),
		"counter": metaFor(t, registry, counterRow{}),
	}, dialect
}

func TestUpsertInsertsThenUpdatesOnTheUniqueKey(t *testing.T) {
	first := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := &ticker{now: first}
	store, metas := upsertStore(t, clock)
	ctx := context.Background()
	key := []string{"CartID", "BookID"}

	line := cartLine{CartID: 1, BookID: 7, Quantity: 1, Note: "gift"}
	if err := store.Upsert(ctx, metas["cart"], &line, key); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if line.ID == 0 {
		t.Fatal("the primary key was not filled on insert")
	}

	clock.now = first.Add(time.Hour)
	again := cartLine{CartID: 1, BookID: 7, Quantity: 3, Note: "wrap"}
	if err := store.Upsert(ctx, metas["cart"], &again, key); err != nil {
		t.Fatalf("update: %v", err)
	}
	if again.ID != line.ID {
		t.Fatalf("primary key = %d, want the existing row's %d", again.ID, line.ID)
	}
	if !again.CreatedAt.Equal(first) {
		t.Fatalf("dest created = %v, want the stored %v", again.CreatedAt, first)
	}

	var rows []cartLine
	if err := store.List(ctx, metas["cart"], db.Query{}, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.Quantity != 3 || row.Note != "wrap" {
		t.Fatalf("row = %+v, want the new values", row)
	}
	if !row.CreatedAt.Equal(first) || !row.UpdatedAt.Equal(first.Add(time.Hour)) {
		t.Fatalf("created %v updated %v; want created kept and updated advanced", row.CreatedAt, row.UpdatedAt)
	}

	other := cartLine{CartID: 2, BookID: 7, Quantity: 5}
	if err := store.Upsert(ctx, metas["cart"], &other, key); err != nil || other.ID == line.ID {
		t.Fatalf("another cart: err %v, id %d", err, other.ID)
	}
}

func TestUpsertOnTheOnlyUniqueColumn(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	item := skuItem{SKU: "A-1", Price: 100}
	if err := store.Upsert(ctx, metas["sku"], &item, []string{"SKU"}); err != nil {
		t.Fatal(err)
	}
	changed := skuItem{SKU: "A-1", Price: 250}
	if err := store.Upsert(ctx, metas["sku"], &changed, []string{"SKU"}); err != nil {
		t.Fatal(err)
	}
	var read skuItem
	if err := store.Get(ctx, metas["sku"], item.ID, &read); err != nil || read.Price != 250 || changed.ID != item.ID {
		t.Fatalf("read %+v err %v, changed.ID %d", read, err, changed.ID)
	}
}

func TestUpsertOnThePrimaryKey(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	row := counterRow{ID: 40, Hits: 1}
	if err := store.Upsert(ctx, metas["counter"], &row, []string{"ID"}); err != nil {
		t.Fatal(err)
	}
	row.Hits = 2
	if err := store.Upsert(ctx, metas["counter"], &row, []string{"ID"}); err != nil {
		t.Fatal(err)
	}
	var read counterRow
	if err := store.Get(ctx, metas["counter"], int64(40), &read); err != nil || read.Hits != 2 {
		t.Fatalf("read %+v err %v", read, err)
	}
	fresh := counterRow{Hits: 9}
	if err := store.Create(ctx, metas["counter"], &fresh); err != nil || fresh.ID <= 40 {
		t.Fatalf("a later Create got id %d (err %v); the sequence did not move past 40", fresh.ID, err)
	}
}

func TestUpsertRefusesBeforeSQL(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	for _, tt := range []struct {
		name     string
		conflict []string
		line     cartLine
	}{
		{"undeclared columns", []string{"BookID"}, cartLine{CartID: 1, BookID: 1}},
		{"part of a key plus another column", []string{"CartID", "Quantity"}, cartLine{CartID: 1, BookID: 1}},
		{"no columns", nil, cartLine{CartID: 1, BookID: 1}},
		{"unknown field", []string{"Nope"}, cartLine{CartID: 1, BookID: 1}},
		{"a primary key with a unique key", []string{"CartID", "BookID"}, cartLine{ID: 9, CartID: 1, BookID: 1}},
		{"the primary key left zero", []string{"ID"}, cartLine{CartID: 1, BookID: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			line := tt.line
			if err := store.Upsert(ctx, metas["cart"], &line, tt.conflict); !errors.Is(err, db.ErrUpsertTarget) {
				t.Fatalf("error = %v, want ErrUpsertTarget", err)
			}
		})
	}
	var rows []cartLine
	if err := store.List(ctx, metas["cart"], db.Query{}, &rows); err != nil || len(rows) != 0 {
		t.Fatalf("rows %d err %v", len(rows), err)
	}
}

func TestUpsertValidatesLikeCreate(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	line := cartLine{CartID: 1, BookID: 1, Note: "much too long"}
	var tooLong *db.ValueTooLongError
	if err := store.Upsert(context.Background(), metas["cart"], &line, []string{"CartID", "BookID"}); !errors.As(err, &tooLong) {
		t.Fatalf("error = %v, want *ValueTooLongError", err)
	}
}

// MySQL's ON DUPLICATE KEY UPDATE fires on any unique key, so a table with
// more than one cannot say which row an upsert meant.
func TestUpsertWithSeveralUniqueKeys(t *testing.T) {
	store, metas, dialect := upsertStoreOn(t, &ticker{now: time.Now()})
	ctx := context.Background()
	book := isbnBook{ISBN: "9780441013593", Slug: "dune", Title: "Dune"}
	err := store.Upsert(ctx, metas["isbn"], &book, []string{"ISBN"})
	if dialect == db.MySQL {
		if !errors.Is(err, db.ErrUpsertTarget) {
			t.Fatalf("MySQL: error = %v, want ErrUpsertTarget", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	renamed := isbnBook{ISBN: "9780441013593", Slug: "dune-1965", Title: "Dune (1965)"}
	if err := store.Upsert(ctx, metas["isbn"], &renamed, []string{"ISBN"}); err != nil || renamed.ID != book.ID {
		t.Fatalf("err %v id %d", err, renamed.ID)
	}
}

// D24: one sentinel covers every refusal, the soft-delete one included.
func TestUpsertRefusesASoftDeleteModelWithTheSentinel(t *testing.T) {
	registry := model.NewRegistry()
	if err := registry.Register(sdShelf{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, dialect := testdb.Open(t)
	store := db.NewStore(sqlDB, dialect)
	shelf := sdShelf{Name: "fiction"}
	err := store.Upsert(context.Background(), metaFor(t, registry, sdShelf{}), &shelf, []string{"ID"})
	if !errors.Is(err, db.ErrUpsertTarget) {
		t.Fatalf("error = %v, want ErrUpsertTarget", err)
	}
}

func TestUpsertAddIncrementsOnConflictAndReadsBack(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()

	first := skuItem{SKU: "B-1", Price: 2}
	if err := store.Upsert(ctx, metas["sku"], &first, []string{"SKU"}, db.UpsertAdd("Price")); err != nil {
		t.Fatal(err)
	}
	if first.Price != 2 {
		t.Fatalf("first.Price = %d, want 2", first.Price)
	}

	second := skuItem{SKU: "B-1", Price: 3}
	if err := store.Upsert(ctx, metas["sku"], &second, []string{"SKU"}, db.UpsertAdd("Price")); err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || second.Price != 5 {
		t.Fatalf("second = %+v, want ID=%d Price=5", second, first.ID)
	}

	// Non-numeric / unknown / PK / conflict fields are refused before SQL.
	for _, bad := range []string{"Missing", "ID", "SKU"} {
		badItem := skuItem{SKU: "B-1", Price: 1}
		if err := store.Upsert(ctx, metas["sku"], &badItem, []string{"SKU"}, db.UpsertAdd(bad)); !errors.Is(err, db.ErrUpsertTarget) {
			t.Fatalf("UpsertAdd(%q) = %v, want ErrUpsertTarget", bad, err)
		}
	}
}

func TestUpsertRejectsNonStructAndMismatchedMeta(t *testing.T) {
	store, metas := upsertStore(t, &ticker{now: time.Now()})
	ctx := context.Background()
	n := 42
	if err := store.Upsert(ctx, metas["sku"], &n, []string{"ID"}); err == nil {
		t.Fatal("Upsert accepted *int")
	}
	other := counterRow{Hits: 1}
	if err := store.Upsert(ctx, metas["sku"], &other, []string{"SKU"}); err == nil {
		t.Fatal("Upsert accepted mismatched struct")
	}
}

// Every caller must read the total its own increment produced.
func TestConcurrentUpsertAddReadsItsOwnTotal(t *testing.T) {
	store, metas, dialect := upsertStoreOn(t, &ticker{now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)})
	if dialect != db.Postgres {
		t.Skip("SQLite has one writer, and MySQL reads the total with a second statement")
	}
	const callers = 20
	totals := make(chan int64, callers)
	var group sync.WaitGroup
	for range callers {
		group.Go(func() {
			line := cartLine{CartID: 1, BookID: 7, Quantity: 1}
			if err := store.Upsert(context.Background(), metas["cart"], &line, []string{"CartID", "BookID"}, db.UpsertAdd("Quantity")); err != nil {
				t.Error(err)
			}
			totals <- line.Quantity
		})
	}
	group.Wait()
	close(totals)
	seen := map[int64]bool{}
	for total := range totals {
		if seen[total] {
			t.Errorf("two callers read the total %d", total)
		}
		seen[total] = true
	}
	if len(seen) != callers {
		t.Fatalf("%d different totals, want %d", len(seen), callers)
	}
}

type visitRow struct {
	ID        int64 `tango:"pk"`
	Hits      int64
	Spent     model.Decimal `tango:"decimal=10:2"`
	CreatedAt time.Time     `tango:"created"`
}

func TestUpsertOnThePrimaryKeyReadsBackStoredValues(t *testing.T) {
	registry := model.NewRegistry()
	if err := registry.Register(visitRow{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, registry.All())
	clock := &ticker{now: time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)}
	store := db.NewStore(sqlDB, dialect)
	store.UseClock(clock.read)
	meta, first := metaFor(t, registry, visitRow{}), clock.now
	for want := int64(1); want <= 2; want++ {
		row := visitRow{ID: 40, Hits: 1, Spent: model.MustDecimal("1.5")}
		if err := store.Upsert(context.Background(), meta, &row, []string{"ID"}, db.UpsertAdd("Hits", "Spent")); err != nil {
			t.Fatal(err)
		}
		if row.ID != 40 || row.Hits != want || !row.CreatedAt.Equal(first) || row.CreatedAt.Location() != time.UTC {
			t.Fatalf("round %d: %+v", want, row)
		}
		if spent := []string{"", "1.50", "3.00"}[want]; row.Spent.String() != spent {
			t.Fatalf("spent = %s, want %s", row.Spent, spent)
		}
		clock.now = clock.now.Add(time.Hour)
	}
	next := visitRow{Hits: 1}
	if err := store.Create(context.Background(), meta, &next); err != nil || next.ID <= 40 {
		t.Fatalf("the next id is %d (%v), want one past 40", next.ID, err)
	}
}

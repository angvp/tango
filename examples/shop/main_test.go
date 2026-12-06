package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/migration"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"

	"shop/migrations"
)

type testShop struct {
	handler http.Handler
	store   *db.Store
	meta    model.ModelMeta
}

func newTestShop(t *testing.T) testShop {
	t.Helper()
	sqlDB, dialect := testdb.Open(t)
	if err := migration.ApplyPending(t.Context(), sqlDB, dialect, migrations.Migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	store := db.NewStore(sqlDB, dialect)
	config := appConfig(store)
	handler, err := buildHandler(config, store)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}
	registry, err := tango.BuildRegistry(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	meta, ok := registry.Models().Get("Product")
	if !ok {
		t.Fatal("Product is not registered")
	}
	return testShop{handler: handler, store: store, meta: meta}
}

func (s testShop) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/products/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

func (s testShop) total(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/products/total/", nil))
	var out map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("total: %d %s %v", rec.Code, rec.Body.String(), err)
	}
	return out["total"]
}

func TestCreateStampsTheTimestampsAndKeepsThePriceExact(t *testing.T) {
	shop := newTestShop(t)
	rec := shop.post(t, `{"Name":"cake","Price":"19.99"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created Product
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Price.String() != "19.99" || created.Currency != "" && created.Currency != "CAD" {
		t.Errorf("created = %+v", created)
	}
	if created.CreatedAt.IsZero() || !created.CreatedAt.Equal(created.UpdatedAt) || time.Since(created.CreatedAt) > time.Minute {
		t.Errorf("CreatedAt = %v, UpdatedAt = %v; want one recent instant", created.CreatedAt, created.UpdatedAt)
	}
}

func TestTotalAddsPricesExactly(t *testing.T) {
	shop := newTestShop(t)
	for _, price := range []string{"0.10", "0.20", "19.99"} {
		if rec := shop.post(t, `{"Name":"x","Price":"`+price+`"}`); rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", price, rec.Code, rec.Body.String())
		}
	}
	if got := shop.total(t); got != "20.29" {
		t.Errorf("total = %s, want 20.29 (0.1 + 0.2 + 19.99 with no float error)", got)
	}
}

func TestAPriceTheColumnCannotHoldIsRefused(t *testing.T) {
	shop := newTestShop(t)
	for _, price := range []string{"1.005", "123456789.00"} {
		if rec := shop.post(t, `{"Name":"x","Price":"`+price+`"}`); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("price %s: status = %d, want 422", price, rec.Code)
		}
	}
	if got := shop.total(t); got != "0.00" && got != "0" {
		t.Errorf("total after refusals = %s, want zero", got)
	}
}

func TestUpdateMovesUpdatedAtAndSoftDeleteLeavesTheTotal(t *testing.T) {
	shop := newTestShop(t)
	ctx := context.Background()
	clock := time.Date(2026, time.June, 12, 9, 0, 0, 0, time.UTC)
	shop.store.UseClock(func() time.Time { return clock })

	product := Product{Name: "cake", Price: model.MustDecimal("5.50")}
	if err := shop.store.Create(ctx, shop.meta, &product); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Hour)
	product.Price = model.MustDecimal("6.00")
	if err := shop.store.Update(ctx, shop.meta, &product); err != nil {
		t.Fatal(err)
	}
	if !product.CreatedAt.Equal(time.Date(2026, time.June, 12, 9, 0, 0, 0, time.UTC)) || !product.UpdatedAt.Equal(clock) {
		t.Errorf("CreatedAt = %v, UpdatedAt = %v", product.CreatedAt, product.UpdatedAt)
	}
	if got := shop.total(t); got != "6.00" {
		t.Errorf("total = %s, want 6.00", got)
	}
	if err := shop.store.Delete(ctx, shop.meta, product.ID); err != nil {
		t.Fatal(err)
	}
	if got := shop.total(t); got != "0.00" && got != "0" {
		t.Errorf("total after delete = %s, want zero: a soft-deleted row is left out", got)
	}
}

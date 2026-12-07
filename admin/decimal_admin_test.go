package admin_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/model"
)

type decimalProduct struct {
	ID    int64 `tango:"pk"`
	Name  string
	Price model.Decimal `tango:"decimal=10:2"`
}

const decimalProductPath = "/admin/decimal_product/"

func buildDecimalAdmin(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	registry := tango.NewRegistry()
	if err := registry.Models().Register(decimalProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Admin().Register(decimalProduct{}, admin.Options{ListDisplay: []string{"Name", "Price"}}); err != nil {
		t.Fatal(err)
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := registry.Register(admin.New(store)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	return handler, sqlDB
}

func TestDecimalFieldIsATextInputAndSavesTheExactAmount(t *testing.T) {
	handler, sqlDB := buildDecimalAdmin(t)
	form := doRequest(t, handler, http.MethodGet, decimalProductPath+"new/", nil)
	if !strings.Contains(form.Body.String(), `type="text" name="Price"`) {
		t.Error("the Price field is not a text input")
	}
	if response := doRequest(t, handler, http.MethodPost, decimalProductPath+"new/", url.Values{"Name": {"cake"}, "Price": {"19.99"}}); response.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", response.Code)
	}
	var stored model.Decimal
	if err := sqlDB.QueryRow(`SELECT price FROM decimal_product WHERE name = 'cake'`).Scan(&stored); err != nil || stored.String() != "19.99" {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	list := doRequest(t, handler, http.MethodGet, decimalProductPath, nil)
	if !strings.Contains(list.Body.String(), "19.99") {
		t.Error("the changelist does not show 19.99")
	}
}

func TestDecimalFieldRefusesBadAndOverlongAmounts(t *testing.T) {
	handler, sqlDB := buildDecimalAdmin(t)
	for _, bad := range []string{"abc", "1e3", "$5", "1,000.00", "5.123", "123456789.00"} {
		response := doRequest(t, handler, http.MethodPost, decimalProductPath+"new/", url.Values{"Name": {"bad"}, "Price": {bad}})
		if response.Code == http.StatusFound {
			t.Errorf("%q was accepted", bad)
		}
	}
	var n int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM decimal_product`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows saved from rejected input, %v", n, err)
	}
	response := doRequest(t, handler, http.MethodPost, decimalProductPath+"new/", url.Values{"Name": {"bad"}, "Price": {"abc"}})
	if !strings.Contains(response.Body.String(), "Enter an amount such as 12.50") {
		t.Error("the decimal message is missing")
	}
}

// A cleared amount is an error, not a silent zero.
func TestDecimalFieldRefusesABlankAmount(t *testing.T) {
	handler, sqlDB := buildDecimalAdmin(t)
	for _, blank := range []string{"", "   "} {
		response := doRequest(t, handler, http.MethodPost, decimalProductPath+"new/", url.Values{"Name": {"free"}, "Price": {blank}})
		if response.Code == http.StatusFound {
			t.Fatalf("blank amount %q was accepted", blank)
		}
		if !strings.Contains(response.Body.String(), "Enter an amount") {
			t.Errorf("blank amount %q: no message", blank)
		}
	}
	var n int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM decimal_product`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows saved from a blank amount, %v", n, err)
	}
}

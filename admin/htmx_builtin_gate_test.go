package admin_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

// TestHTMXRequestFromNonStaffToBuiltInRoutesGets403WithRefresh sends HTMX
// requests from a signed-in non-staff account, with a valid CSRF token, to
// the admin's own model routes that change data. The shared gate must answer
// 403 with HX-Refresh and the change must not happen.
func TestHTMXRequestFromNonStaffToBuiltInRoutesGets403WithRefresh(t *testing.T) {
	registry := tango.NewRegistry()
	if err := registry.Models().Register(crudProduct{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Admin().Register(crudProduct{}, bulkProductOptions()); err != nil {
		t.Fatal(err)
	}
	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := admin.CreateAccount(context.Background(), store, "guest", "secret", admin.WithoutStaff()); err != nil {
		t.Fatal(err)
	}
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
	id := seedProduct(t, sqlDB, "Kept", 7)
	idText := strconv.FormatInt(id, 10)
	guest := loginAndGetSessionCookie(t, handler, "guest", "secret")
	sum := sha256.Sum256([]byte(guest.Value))
	token := hex.EncodeToString(sum[:])
	headers := htmxHeaders("http://example.com" + crudBasePath)

	tests := map[string]struct {
		path string
		form url.Values
	}{
		"delete one row": {crudBasePath + idText + "/delete/", url.Values{"csrf_token": {token}}},
		"bulk delete": {bulkDeletePath, func() url.Values {
			form := bulkForm(1, id)
			form.Set("csrf_token", token)
			return form
		}()},
		"edit a row": {crudBasePath + idText + "/", url.Values{"csrf_token": {token}, "Name": {"Changed"}, "Price": {"1"}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			response := gateRequest(handler, http.MethodPost, test.path, headers, guest, test.form)

			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", response.Code)
			}
			if got := response.Header().Get("HX-Refresh"); got != "true" {
				t.Errorf("HX-Refresh = %q, want true", got)
			}
			if got := response.Header().Get("HX-Redirect"); got != "" {
				t.Errorf("HX-Redirect = %q, want none for a signed-in account", got)
			}
			var name string
			var price float64
			if err := sqlDB.QueryRow(`SELECT name, price FROM crud_product WHERE id = $1`, id).Scan(&name, &price); err != nil {
				t.Fatalf("the row is gone after a non-staff HTMX request: %v", err)
			}
			if name != "Kept" || price != 7 {
				t.Errorf("row = (%q, %v), want (\"Kept\", 7): the non-staff request changed it", name, price)
			}
		})
	}
}

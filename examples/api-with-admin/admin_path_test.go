package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTheAdminMovesToADMINPATH: the variable moves the whole admin, and the
// public home page does not say where to.
func TestTheAdminMovesToADMINPATH(t *testing.T) {
	for _, tt := range []struct{ path, serves, missing string }{
		{"", "/admin/login/", "/back-office/login/"},
		{"/back-office/", "/back-office/login/", "/admin/login/"},
	} {
		t.Run("ADMIN_PATH="+tt.path, func(t *testing.T) {
			t.Setenv("ADMIN_PATH", tt.path)
			handler, _, _ := newTestServer(t)
			get := func(path string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				return rec
			}
			if rec := get(tt.serves); rec.Code != http.StatusOK {
				t.Errorf("GET %s = %d, want 200", tt.serves, rec.Code)
			}
			if rec := get(tt.missing); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", tt.missing, rec.Code)
			}
			home := get("/").Body.String()
			if linked := strings.Contains(home, "/admin/"); linked != (tt.path == "") {
				t.Errorf("home page links to /admin/: %v", linked)
			}
			if strings.Contains(home, "back-office") {
				t.Error("the home page gives the chosen admin path away")
			}
		})
	}
}

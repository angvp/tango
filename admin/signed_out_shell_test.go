package admin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/net/html"

	"github.com/angvp/tango/admin"
)

// signedOutShell reports what of the admin's navigation a page shows.
type signedOutShell struct {
	sidebars, menuButtons, backdrops, modelNavs int
}

func shellOf(t *testing.T, body string) signedOutShell {
	t.Helper()
	doc := parseShell(t, body)
	count := func(match func(*html.Node) bool) int { return len(findAll(doc, match)) }
	return signedOutShell{
		sidebars:    count(func(n *html.Node) bool { return attrValue(n, "id") == "sidebar" }),
		menuButtons: count(func(n *html.Node) bool { _, ok := attrOf(n, "data-admin-nav-open"); return ok }),
		backdrops:   count(func(n *html.Node) bool { return attrValue(n, "id") == "sidebar-backdrop" }),
		modelNavs:   count(func(n *html.Node) bool { return n.Data == "nav" && attrValue(n, "aria-label") == "Models" }),
	}
}

// A page served without a staff session shows no sidebar: the sign-in page
// stands alone, and a non-staff account's 403 offers no model navigation.
func TestPagesWithoutAStaffSessionShowNoSidebar(t *testing.T) {
	handler, store, _ := buildAdminHandlerWithStore(t)
	if err := admin.CreateAccount(context.Background(), store, "guest", "secret", admin.WithoutStaff()); err != nil {
		t.Fatal(err)
	}
	guest := loginAndGetSessionCookie(t, handler, "guest", "secret")

	forbidden := httptest.NewRequest(http.MethodGet, "/admin/", nil)
	forbidden.AddCookie(guest)
	forbiddenResponse := httptest.NewRecorder()
	handler.ServeHTTP(forbiddenResponse, forbidden)
	if forbiddenResponse.Code != http.StatusForbidden {
		t.Fatalf("non-staff /admin/ status = %d, want 403", forbiddenResponse.Code)
	}

	pages := map[string]string{
		"sign-in":            doRequest(t, handler, http.MethodGet, "/admin/login/", nil).Body.String(),
		"non-staff 403 page": forbiddenResponse.Body.String(),
	}
	for name, body := range pages {
		if got := shellOf(t, body); got != (signedOutShell{}) {
			t.Errorf("%s: %+v, want no sidebar, backdrop, model nav or menu button", name, got)
		}
	}
}

// A staff page keeps the sidebar and its menu button.
func TestStaffPagesKeepTheSidebar(t *testing.T) {
	handler, _ := buildProductAdmin(t)
	got := shellOf(t, doRequest(t, handler, http.MethodGet, crudBasePath, nil).Body.String())
	want := signedOutShell{sidebars: 1, menuButtons: 1, backdrops: 1, modelNavs: 1}
	if got != want {
		t.Errorf("staff list page: %+v, want %+v", got, want)
	}
}

// With the sidebar gone, the sign-in page carries the configured brand name.
func TestSignInPageShowsTheBrandName(t *testing.T) {
	handler, _ := buildBrandedProductAdmin(t)
	doc := parseShell(t, doRequest(t, handler, http.MethodGet, "/admin/login/", nil).Body.String())
	headings := findAll(doc, func(n *html.Node) bool { return n.Data == "h1" })
	if len(headings) != 1 || textOf(headings[0]) != "Acme Admin" {
		var texts []string
		for _, h := range headings {
			texts = append(texts, textOf(h))
		}
		t.Errorf("sign-in headings = %q, want one reading Acme Admin", texts)
	}
}

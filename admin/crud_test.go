package admin_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

type crudProduct struct {
	ID    int64 `tango:"pk"`
	Name  string
	Price float64
}

const crudBasePath = "/admin/crud_product/"

func buildProductAdmin(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()

	return buildProductAdminWithOptions(t, admin.Options{
		ListDisplay: []string{"Name", "Price"},
		Search:      []string{"Name"},
		Ordering:    []string{"Name"},
	})
}

func buildProductAdminWithOptions(t *testing.T, options admin.Options, adminOpts ...admin.Option) (http.Handler, *sql.DB) {
	t.Helper()

	registry := tango.NewRegistry()
	if err := registry.Models().Register(crudProduct{}); err != nil {
		t.Fatalf("register model: %v", err)
	}
	if err := registry.Admin().Register(crudProduct{}, options); err != nil {
		t.Fatalf("register admin model: %v", err)
	}

	sqlDB, store := migratedAdminDB(t, registry)
	seedAdminAccountAndSession(t, sqlDB, store)
	if err := registry.Register(admin.New(store, adminOpts...)); err != nil {
		t.Fatalf("register admin app: %v", err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}

	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("build handler: %v", err)
	}

	return handler, sqlDB
}

func seedProduct(t *testing.T, sqlDB *sql.DB, name string, price float64) int64 {
	t.Helper()

	return insertReturningID(t, sqlDB, `INSERT INTO crud_product (name, price) VALUES ($1, $2) RETURNING id`, name, price)
}

func countProducts(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()

	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM crud_product`).Scan(&count); err != nil {
		t.Fatalf("count products: %v", err)
	}
	return count
}

func productExists(t *testing.T, sqlDB *sql.DB, id int64) bool {
	t.Helper()

	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM crud_product WHERE id = $1`, id).Scan(&count); err != nil {
		t.Fatalf("check product exists: %v", err)
	}
	return count > 0
}

func getProduct(t *testing.T, sqlDB *sql.DB, id int64) crudProduct {
	t.Helper()

	var product crudProduct
	if err := sqlDB.QueryRow(`SELECT id, name, price FROM crud_product WHERE id = $1`, id).Scan(&product.ID, &product.Name, &product.Price); err != nil {
		t.Fatalf("get product: %v", err)
	}
	return product
}

func doRequest(t *testing.T, handler http.Handler, method, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	var body *strings.Reader
	sendsForm := form != nil || method == http.MethodPost
	if sendsForm {
		submitted := url.Values{}
		for key, values := range form {
			submitted[key] = values
		}
		submitted.Set("csrf_token", testSessionCSRFToken)
		body = strings.NewReader(submitted.Encode())
	} else {
		body = strings.NewReader("")
	}
	request := httptest.NewRequest(method, path, body)
	if sendsForm {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.AddCookie(&http.Cookie{Name: "tango_admin_session", Value: testSessionToken})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

const testSessionToken = "test-session-token"

// testSessionCSRFToken is the CSRF token admin's csrf.go derives from
// testSessionToken (sha256 hex) — computed independently here since these
// are external (admin_test) tests with no access to admin's unexported
// sessionCSRFToken helper.
var testSessionCSRFToken = func() string {
	sum := sha256.Sum256([]byte(testSessionToken))
	return hex.EncodeToString(sum[:])
}()

// --- List view (ticket 06) ---

func TestListViewRendersListDisplayColumns(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Widget", 9.99)

	response := doRequest(t, handler, http.MethodGet, crudBasePath, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(response.Body.String(), "Widget") {
		t.Fatalf("body does not contain seeded product name: %s", response.Body.String())
	}
}

func TestListViewPaginatesResults(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 30; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%02d", i), float64(i))
	}

	page1 := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=1", nil)
	page2 := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=2", nil)

	if !strings.Contains(page1.Body.String(), "Item01") {
		t.Fatal("page 1 does not contain Item01")
	}
	if strings.Contains(page1.Body.String(), "Item26") {
		t.Fatal("page 1 unexpectedly contains Item26")
	}
	if !strings.Contains(page2.Body.String(), "Item26") {
		t.Fatal("page 2 does not contain Item26")
	}
}

func TestListViewExactPageSizeShowsNoPhantomNextPage(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 25; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%02d", i), float64(i))
	}

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=1", nil)
	body := response.Body.String()

	if !strings.Contains(body, "25 crud products") {
		t.Fatalf("body does not report the true total count:\n%s", body)
	}
	if strings.Contains(body, "Next page") {
		t.Fatalf("body offers a next page when all 25 rows already fit on page 1:\n%s", body)
	}
}

func TestListViewManyPagesShowsPageLinksAndTotalCount(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 100; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%03d", i), float64(i))
	}

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=1", nil)
	body := response.Body.String()

	if !strings.Contains(body, "Showing 1 to 25 of 100 crud products") {
		t.Fatalf("body does not report the true total count:\n%s", body)
	}
	if !strings.Contains(body, "Next page") {
		t.Fatalf("page 1 of 4 should offer a next page:\n%s", body)
	}
	for _, page := range []string{"?page=2", "?page=3", "?page=4"} {
		if !strings.Contains(body, page) {
			t.Fatalf("expected a link to %s among the page links:\n%s", page, body)
		}
	}
}

func TestListViewDefaultsToPageOne(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Solo", 1)

	withoutPage := doRequest(t, handler, http.MethodGet, crudBasePath, nil)
	withPage := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=1", nil)

	if withoutPage.Body.String() != withPage.Body.String() {
		t.Fatal("default page differs from explicit page=1")
	}
}

func TestListViewEmptyModelRendersWithoutError(t *testing.T) {
	handler, _ := buildProductAdmin(t)

	response := doRequest(t, handler, http.MethodGet, crudBasePath, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
}

// --- Create view (ticket 08) ---

func TestCreateViewRendersInputsForEditableFields(t *testing.T) {
	handler, _ := buildProductAdmin(t)

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"new/", nil)
	body := response.Body.String()
	if !strings.Contains(body, `name="Name"`) || !strings.Contains(body, `name="Price"`) {
		t.Fatalf("form missing editable field inputs: %s", body)
	}
	if strings.Contains(body, `name="ID"`) {
		t.Fatal("form unexpectedly renders the primary key field")
	}
}

func TestCreateViewValidSubmissionCreatesRowAndRedirects(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)

	response := doRequest(t, handler, http.MethodPost, crudBasePath+"new/", url.Values{
		"Name":  {"New Product"},
		"Price": {"12.5"},
	})

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	if countProducts(t, sqlDB) != 1 {
		t.Fatalf("product count = %d, want 1", countProducts(t, sqlDB))
	}
}

func TestCreateViewMalformedSubmissionReRendersWithError(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)

	response := doRequest(t, handler, http.MethodPost, crudBasePath+"new/", url.Values{
		"Name":  {"Broken"},
		"Price": {"not-a-number"},
	})

	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnprocessableEntity)
	}
	if countProducts(t, sqlDB) != 0 {
		t.Fatal("a row was created despite malformed submission")
	}
}

func TestCreateViewIgnoresSubmittedPrimaryKey(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)

	response := doRequest(t, handler, http.MethodPost, crudBasePath+"new/", url.Values{
		"ID":    {"999"},
		"Name":  {"Ignored PK"},
		"Price": {"1"},
	})

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	if productExists(t, sqlDB, 999) {
		t.Fatal("submitted primary key 999 was used, want autoincrement")
	}
}

// --- Search (ticket 14) ---

func TestSearchFiltersRowsMatchingSearchFields(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Hammer", 10)
	seedProduct(t, sqlDB, "Screwdriver", 5)

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=Hammer", nil)
	body := response.Body.String()
	if !strings.Contains(body, "Hammer") {
		t.Fatal("search result missing matching row")
	}
	if strings.Contains(body, "Screwdriver") {
		t.Fatal("search result contains non-matching row")
	}
}

func TestSearchNoMatchReturnsEmptyResults(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Hammer", 10)

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=NoSuchThing", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if strings.Contains(response.Body.String(), "Hammer") {
		t.Fatal("body unexpectedly contains a non-matching row")
	}
}

func TestSearchEmptyQueryReturnsUnfilteredList(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Hammer", 10)

	withQuery := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=", nil)
	withoutQuery := doRequest(t, handler, http.MethodGet, crudBasePath, nil)

	if !strings.Contains(withQuery.Body.String(), "Hammer") {
		t.Fatal("empty query unexpectedly filtered out row")
	}
	if !strings.Contains(withoutQuery.Body.String(), "Hammer") {
		t.Fatal("unfiltered list missing row")
	}
}

func TestSearchComposesWithPagination(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 30; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Tool%02d", i), float64(i))
	}

	page1 := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=Tool&page=1", nil)
	page2 := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=Tool&page=2", nil)

	if !strings.Contains(page1.Body.String(), "Tool01") {
		t.Fatal("search page 1 missing expected row")
	}
	if strings.Contains(page1.Body.String(), "Tool26") {
		t.Fatal("search page 1 unexpectedly contains page 2's row")
	}
	if !strings.Contains(page2.Body.String(), "Tool26") {
		t.Fatal("search page 2 missing expected row")
	}
}

func TestSearchWithNoSearchFieldsIsNoOp(t *testing.T) {
	handler, sqlDB := buildProductAdminWithOptions(t, admin.Options{
		ListDisplay: []string{"Name", "Price"},
	})
	seedProduct(t, sqlDB, "Hammer", 10)

	response := doRequest(t, handler, http.MethodGet, crudBasePath+"?q=NoMatch", nil)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(response.Body.String(), "Hammer") {
		t.Fatal("query with no search fields unexpectedly filtered out row")
	}
}

// --- Edit view (ticket 10) ---

func TestEditViewPrefillsFormWithCurrentValues(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Existing", 5)

	response := doRequest(t, handler, http.MethodGet, fmt.Sprintf("%s%d/", crudBasePath, id), nil)
	body := response.Body.String()

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(body, `value="Existing"`) {
		t.Fatalf("form missing current name value: %s", body)
	}
	if !strings.Contains(body, `value="5"`) {
		t.Fatalf("form missing current price value: %s", body)
	}
	if strings.Contains(body, `name="ID"`) {
		t.Fatal("form unexpectedly renders the primary key field")
	}
}

func TestEditViewUnknownPrimaryKeyReturns404(t *testing.T) {
	handler, _ := buildProductAdmin(t)

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := doRequest(t, handler, method, crudBasePath+"999/", url.Values{
			"Name":  {"Missing"},
			"Price": {"1"},
		})

		if response.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d", method, response.Code, http.StatusNotFound)
		}
	}
}

func TestEditViewValidSubmissionUpdatesRowAndRedirects(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Old", 5)

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/", crudBasePath, id), url.Values{
		"Name":  {"Updated"},
		"Price": {"12.5"},
	})

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	if location := response.Header().Get("Location"); location != crudBasePath {
		t.Fatalf("Location = %q, want %q", location, crudBasePath)
	}

	product := getProduct(t, sqlDB, id)
	if product.Name != "Updated" || product.Price != 12.5 {
		t.Fatalf("product = %+v, want updated name and price", product)
	}
}

func TestEditViewMalformedSubmissionReRendersWithError(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Original", 5)

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/", crudBasePath, id), url.Values{
		"Name":  {"Submitted"},
		"Price": {"not-a-number"},
	})
	body := response.Body.String()

	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnprocessableEntity)
	}
	if !strings.Contains(body, "Price") {
		t.Fatalf("body missing field error: %s", body)
	}
	if !strings.Contains(body, `value="Submitted"`) {
		t.Fatalf("body missing submitted value: %s", body)
	}

	product := getProduct(t, sqlDB, id)
	if product.Name != "Original" || product.Price != 5 {
		t.Fatalf("product = %+v, want original values unchanged", product)
	}
}

// --- Delete view (ticket 12) ---

func TestDeleteViewGetRendersConfirmationWithoutDeleting(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Disposable", 1)

	response := doRequest(t, handler, http.MethodGet, fmt.Sprintf("%s%d/delete/", crudBasePath, id), nil)
	body := response.Body.String()

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(body, "Delete this crud product") || !strings.Contains(body, `<span class="font-medium text-ink">Disposable</span>`) {
		t.Fatalf("body missing delete confirmation: %s", body)
	}
	if !productExists(t, sqlDB, id) {
		t.Fatal("GET delete page removed the row")
	}
}

func TestDeleteViewUnknownPrimaryKeyReturns404(t *testing.T) {
	handler, _ := buildProductAdmin(t)

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := doRequest(t, handler, method, crudBasePath+"999/delete/", nil)

		if response.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d", method, response.Code, http.StatusNotFound)
		}
	}
}

func TestDeleteViewPostRemovesRowAndRedirects(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Disposable", 1)

	response := doRequest(t, handler, http.MethodPost, fmt.Sprintf("%s%d/delete/", crudBasePath, id), nil)

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	if location := response.Header().Get("Location"); location != crudBasePath {
		t.Fatalf("Location = %q, want %q", location, crudBasePath)
	}
	if productExists(t, sqlDB, id) {
		t.Fatal("deleted product still exists")
	}
}

func TestDeleteViewPostOnAlreadyDeletedRowReturns404(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	id := seedProduct(t, sqlDB, "Disposable", 1)
	path := fmt.Sprintf("%s%d/delete/", crudBasePath, id)

	first := doRequest(t, handler, http.MethodPost, path, nil)
	if first.Code != http.StatusFound {
		t.Fatalf("first status = %d, want %d", first.Code, http.StatusFound)
	}

	second := doRequest(t, handler, http.MethodPost, path, nil)
	if second.Code != http.StatusNotFound {
		t.Fatalf("second status = %d, want %d", second.Code, http.StatusNotFound)
	}
}

func TestListViewOutOfRangePageShowsTheLastPage(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 30; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%02d", i), float64(i))
	}

	for _, target := range []string{"?page=3", "?page=999"} {
		body := doRequest(t, handler, http.MethodGet, crudBasePath+target, nil).Body.String()
		if !strings.Contains(body, "Item26") || !strings.Contains(body, "Item30") {
			t.Errorf("%s: rows should be the last page (Item26-Item30):\n%s", target, body)
		}
		if strings.Contains(body, "Item01") {
			t.Errorf("%s: shows rows from page 1", target)
		}
		if strings.Contains(body, "No results") || strings.Contains(body, "Next page") {
			t.Errorf("%s: pager and rows disagree:\n%s", target, body)
		}
	}
}

// The changelist's pager is tango.Paginate's: the ends, two pages either side
// of the current one, and an ellipsis for each gap.
func TestListViewPagerWindowIsPaginates(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 500; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%03d", i), float64(i))
	}
	body := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=10", nil).Body.String()
	for _, page := range []string{"?page=1\"", "?page=8\"", "?page=9\"", "?page=11\"", "?page=12\"", "?page=20\""} {
		if !strings.Contains(body, page) {
			t.Errorf("expected a link to %s", page)
		}
	}
	for _, page := range []string{"?page=2\"", "?page=7\"", "?page=13\"", "?page=19\""} {
		if strings.Contains(body, page) {
			t.Errorf("unexpected link to %s outside the window", page)
		}
	}
	if got := strings.Count(body, "page-ellipsis"); got != 2 {
		t.Errorf("ellipses = %d, want 2", got)
	}
}

func TestListViewClampsPastTheLastPage(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	for i := 1; i <= 30; i++ {
		seedProduct(t, sqlDB, fmt.Sprintf("Item%03d", i), float64(i))
	}
	body := doRequest(t, handler, http.MethodGet, crudBasePath+"?page=99", nil).Body.String()
	if !strings.Contains(body, "Showing 26 to 30 of 30 crud products") || strings.Contains(body, "Next page") {
		t.Fatalf("page 99 of 2 was not clamped to the last page:\n%s", body)
	}
}

package admin_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

// htmxGatePage is an Admin page that records whether its View ran.
func htmxGatePage(runs *int) admin.Page {
	return admin.Page{Path: "stock", Title: "Stock", View: func(ctx *tango.Context) error {
		*runs++
		return admin.RenderPage(ctx, "Stock", "<p>stock</p>")
	}}
}

// gateRequest sends one request with the given headers, cookie and form.
func gateRequest(handler http.Handler, method, path string, headers map[string]string, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	request := httptest.NewRequest(method, path, body)
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func htmxHeaders(currentURL string) map[string]string {
	headers := map[string]string{"HX-Request": "true"}
	if currentURL != "" {
		headers["HX-Current-URL"] = currentURL
	}
	return headers
}

func TestHTMXRequestWithoutSessionGetsHXRedirectToLogin(t *testing.T) {
	runs := 0
	handler, _ := pagesHandlerWith(t, nil, htmxGatePage(&runs))

	tests := map[string]struct {
		currentURL string
		wantNext   string
	}{
		"current page on the same origin": {"http://example.com/admin/stock/?q=dune", "/admin/stock/"},
		"no current URL":                  {"", "/admin/"},
		"current page on another origin":  {"http://evil.example/admin/stock/", "/admin/"},
		"current page outside the admin":  {"http://example.com/shop/", "/admin/"},
		"malformed current URL":           {"http://example.com/%zz", "/admin/"},
		"scheme-relative escape":          {"http://example.com//evil.example/", "/admin/"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			response := gateRequest(handler, http.MethodGet, "/admin/stock/?fragment=rows", htmxHeaders(test.currentURL), nil, nil)

			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", response.Code)
			}
			want := "/admin/login/?next=" + url.QueryEscape(test.wantNext)
			if got := response.Header().Get("HX-Redirect"); got != want {
				t.Errorf("HX-Redirect = %q, want %q", got, want)
			}
			if got := response.Header().Get("Location"); got != "" {
				t.Errorf("Location = %q, want none", got)
			}
		})
	}
	if runs != 0 {
		t.Fatalf("the View ran %d times without a session", runs)
	}
}

func TestHTMXRequestFromNonStaffAccountGetsHXRefresh(t *testing.T) {
	runs := 0
	handler, _ := pagesHandlerWith(t, nil, htmxGatePage(&runs))
	cookie := loginAndGetSessionCookie(t, handler, "guest", "secret")

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		response := gateRequest(handler, method, "/admin/stock/", htmxHeaders("http://example.com/admin/stock/"), cookie, url.Values{})
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", method, response.Code)
		}
		if got := response.Header().Get("HX-Refresh"); got != "true" {
			t.Errorf("%s HX-Refresh = %q, want true", method, got)
		}
	}
	if runs != 0 {
		t.Fatalf("the View ran %d times for a non-staff account", runs)
	}
}

func TestHTMXRequestOnAModelPageUsesTheSameGate(t *testing.T) {
	handler, _ := pagesHandlerWith(t, nil)

	response := gateRequest(handler, http.MethodGet, "/admin/", htmxHeaders("http://example.com/admin/"), nil, nil)

	if response.Code != http.StatusUnauthorized || response.Header().Get("HX-Redirect") != "/admin/login/?next=%2Fadmin%2F" {
		t.Fatalf("status = %d, HX-Redirect = %q; want 401 to the login page", response.Code, response.Header().Get("HX-Redirect"))
	}
}

func TestHTMXPagePostWithoutCSRFTokenGetsHXRefresh(t *testing.T) {
	runs := 0
	handler, _ := pagesHandlerWith(t, nil, htmxGatePage(&runs))
	cookie := loginAndGetSessionCookie(t, handler, "admin", "secret")

	response := gateRequest(handler, http.MethodPost, "/admin/stock/", htmxHeaders("http://example.com/admin/stock/"), cookie,
		url.Values{"csrf_token": {"not-the-token"}})

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
	if got := response.Header().Get("HX-Refresh"); got != "true" {
		t.Errorf("HX-Refresh = %q, want true", got)
	}
	if runs != 0 {
		t.Fatalf("the View ran %d times without a valid token", runs)
	}
}

// Without HX-Request, every branch answers as it did before HTMX support,
// with no HTMX header.
func TestRequestsWithoutHXRequestAreUnchanged(t *testing.T) {
	runs := 0
	handler, _ := pagesHandlerWith(t, nil, htmxGatePage(&runs))
	guest := loginAndGetSessionCookie(t, handler, "guest", "secret")
	staff := loginAndGetSessionCookie(t, handler, "admin", "secret")
	plain := map[string]string{"HX-Current-URL": "http://example.com/admin/other/"}

	noSession := gateRequest(handler, http.MethodGet, "/admin/stock/", plain, nil, nil)
	if noSession.Code != http.StatusSeeOther && noSession.Code != http.StatusFound {
		t.Fatalf("no session status = %d, want a redirect", noSession.Code)
	}
	if got := noSession.Header().Get("Location"); got != "/admin/login/?next=%2Fadmin%2Fstock%2F" {
		t.Errorf("no session Location = %q, want the login page with this page as next", got)
	}

	nonStaff := gateRequest(handler, http.MethodGet, "/admin/stock/", plain, guest, nil)
	badToken := gateRequest(handler, http.MethodPost, "/admin/stock/", plain, staff, url.Values{"csrf_token": {"wrong"}})
	for name, response := range map[string]*httptest.ResponseRecorder{"no session": noSession, "non-staff": nonStaff, "bad token": badToken} {
		for _, header := range []string{"HX-Redirect", "HX-Refresh"} {
			if got := response.Header().Get(header); got != "" {
				t.Errorf("%s: %s = %q on a request without HX-Request", name, header, got)
			}
		}
	}
	if nonStaff.Code != http.StatusForbidden || badToken.Code != http.StatusForbidden {
		t.Errorf("non-staff = %d, bad token = %d; want 403 and 403", nonStaff.Code, badToken.Code)
	}
	if !strings.Contains(nonStaff.Body.String(), "<html") {
		t.Error("the non-staff answer is no longer the full error page")
	}
	if runs != 0 {
		t.Fatalf("the View ran %d times", runs)
	}
}

// A signed-in staff account's HTMX request reaches the View like any other.
func TestHTMXRequestFromStaffReachesTheView(t *testing.T) {
	runs := 0
	handler, _ := pagesHandlerWith(t, nil, htmxGatePage(&runs))
	cookie := loginAndGetSessionCookie(t, handler, "admin", "secret")

	response := gateRequest(handler, http.MethodGet, "/admin/stock/", htmxHeaders("http://example.com/admin/stock/"), cookie, nil)

	if response.Code != http.StatusOK || runs != 1 {
		t.Fatalf("status = %d, runs = %d; want 200 and 1", response.Code, runs)
	}
	for _, header := range []string{"HX-Redirect", "HX-Refresh"} {
		if got := response.Header().Get(header); got != "" {
			t.Errorf("%s = %q on an allowed request", header, got)
		}
	}
}

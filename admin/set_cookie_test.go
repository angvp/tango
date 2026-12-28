package admin_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
)

// overHTTPS is handler behind a proxy that terminates TLS.
func overHTTPS(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
		handler.ServeHTTP(w, r)
	})
}

// setCookieLine returns the one Set-Cookie header a response sends for name,
// or "" when it sends none.
func setCookieLine(t *testing.T, response *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var found []string
	for _, line := range response.Header().Values("Set-Cookie") {
		if strings.HasPrefix(line, name+"=") {
			found = append(found, line)
		}
	}
	if len(found) > 1 {
		t.Fatalf("%d Set-Cookie headers for %s: %q", len(found), name, found)
	}
	return strings.Join(found, "")
}

// TestSetCookieHeadersAreExact pins every attribute of every cookie the admin
// sets or expires. The cookies differ in which of Expires and Max-Age they
// carry, and a browser holding one from an earlier release depends on it.
func TestSetCookieHeadersAreExact(t *testing.T) {
	const expired = `; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=0`
	product := func(t *testing.T, wrap func(http.Handler) http.Handler) http.Handler {
		handler, _ := buildProductAdmin(t)
		return wrap(handler)
	}
	tests := []struct {
		name, cookie string
		send         func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder
		// want is the header up to HttpOnly, as a regular expression.
		want string
	}{
		{"login form", "tango_admin_login_csrf", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return getWithCookies(t, product(t, wrap), "/admin/login/")
		}, `=[\w-]{43}; Path=/admin/login/`},
		{"signed login form", "tango_admin_login_csrf", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return getWithCookies(t, wrap(buildKeyedAdminHandler(t, tango.Secret(adminMasterKey))), "/admin/login/")
		}, `=[\w-]{43}\.[\w-]{43}; Path=/admin/login/`},
		{"login", "tango_admin_session", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			handler, _ := buildLoginTestHandler(t)
			return postLogin(t, wrap(handler), url.Values{"username": {"admin"}, "password": {"correct-password"}})
		}, `=[\w-]{43}; Path=/; Expires=\w{3}, \d\d \w{3} \d{4} \d\d:\d\d:\d\d GMT`},
		{"logout", "tango_admin_session", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return signedRequest(product(t, wrap), http.MethodPost, "/admin/logout/", testSessionToken, url.Values{})
		}, `=; Path=/` + expired},
		{"flash", flashCookieName, func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			handler, sqlDB := buildProductAdminWithOptions(t, bulkProductOptions())
			id := seedProduct(t, sqlDB, "A", 1)
			return signedRequest(wrap(handler), http.MethodPost, bulkDeletePath, testSessionToken, bulkForm(1, id))
		}, `=[\w.-]+; Path=/admin/; Max-Age=300`},
		{"flash shown", flashCookieName, func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return signedRequest(product(t, wrap), http.MethodGet, crudBasePath, testSessionToken, nil, &http.Cookie{Name: flashCookieName, Value: "stale"})
		}, `=; Path=/admin/` + expired},
		{"theme", "tango_admin_theme", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return postTheme(t, product(t, wrap), url.Values{"theme": {"dark"}})
		}, `=dark; Path=/admin/; Max-Age=31536000`},
		{"theme cleared", "tango_admin_theme", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return postTheme(t, product(t, wrap), url.Values{"theme": {"system"}})
		}, `=; Path=/admin/` + expired},
		{"density", "tango_admin_density", func(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.ResponseRecorder {
			return postDensity(t, product(t, wrap), url.Values{"density": {"compact"}}, true)
		}, `=compact; Path=/admin/; Max-Age=31536000`},
	}
	for _, tt := range tests {
		for _, scheme := range []struct {
			name, secure string
			wrap         func(http.Handler) http.Handler
		}{
			{"http", "", func(h http.Handler) http.Handler { return h }},
			{"https", "; Secure", overHTTPS},
		} {
			t.Run(tt.name+" over "+scheme.name, func(t *testing.T) {
				line := setCookieLine(t, tt.send(t, scheme.wrap), tt.cookie)
				want := "^" + tt.cookie + tt.want + "; HttpOnly" + scheme.secure + "; SameSite=Lax$"
				if !regexp.MustCompile(want).MatchString(line) {
					t.Fatalf("Set-Cookie = %q\nwant match %q", line, want)
				}
			})
		}
	}
}

func TestSessionCookieExpiresWithTheSession(t *testing.T) {
	handler, _ := buildLoginTestHandler(t)
	before := time.Now().Truncate(time.Second)
	response := postLogin(t, handler, url.Values{"username": {"admin"}, "password": {"correct-password"}})
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "tango_admin_session" {
			if cookie.Expires.Before(before.Add(24*time.Hour)) || cookie.Expires.After(time.Now().Add(24*time.Hour)) {
				t.Fatalf("Expires = %v, want 24 hours after the login at %v", cookie.Expires, before)
			}
			return
		}
	}
	t.Fatal("login set no session cookie")
}

// signedLoginValue is a login cookie value issued by an app keyed with key.
func signedLoginValue(t *testing.T, key tango.Secret) string {
	t.Helper()
	return fetchLoginCSRF(t, buildKeyedAdminHandler(t, key)).Value
}

func TestLoginFormKeepsAValidCookieAndReplacesAnInvalidOne(t *testing.T) {
	signed := signedLoginValue(t, adminMasterKey)
	otherKey := signedLoginValue(t, "another-master-key-of-thirty-two-bytes!")
	tests := []struct {
		name  string
		key   tango.Secret
		value string
		kept  bool
	}{
		{"no key, any value", "", "an-old-value", true},
		{"no key, signed value", "", signed, true},
		{"no key, empty value", "", "", false},
		{"key, signed value", adminMasterKey, signed, true},
		{"key, unsigned value", adminMasterKey, "an-old-value", false},
		{"key, another key's value", adminMasterKey, otherKey, false},
		{"key, empty value", adminMasterKey, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := getWithCookies(t, buildKeyedAdminHandler(t, tt.key), "/admin/login/", &http.Cookie{Name: "tango_admin_login_csrf", Value: tt.value})
			token := tt.value
			line := setCookieLine(t, response, "tango_admin_login_csrf")
			if tt.kept != (line == "") {
				t.Fatalf("Set-Cookie = %q, want the cookie kept: %v", line, tt.kept)
			}
			if !tt.kept {
				token, _, _ = strings.Cut(strings.TrimPrefix(line, "tango_admin_login_csrf="), ";")
				if token == "" || token == tt.value {
					t.Fatalf("replacement value = %q", token)
				}
			}
			if !strings.Contains(response.Body.String(), `name="csrf_token" value="`+token+`"`) {
				t.Fatalf("the form does not carry the cookie's value %q", token)
			}
		})
	}
}

// The credentials are always wrong, so a request that passes the CSRF check
// is answered 401 and one that does not 403.
func TestLoginCSRFAcceptsOnlyTheCookiesOwnValue(t *testing.T) {
	signed := signedLoginValue(t, adminMasterKey)
	otherKey := signedLoginValue(t, "another-master-key-of-thirty-two-bytes!")
	cookie := func(value string) *http.Cookie {
		return &http.Cookie{Name: "tango_admin_login_csrf", Value: value}
	}
	tests := []struct {
		name   string
		key    tango.Secret
		cookie *http.Cookie
		query  string
		form   url.Values
		want   int
	}{
		{"no key, match", "", cookie("value"), "", url.Values{"csrf_token": {"value"}}, http.StatusUnauthorized},
		{"no key, signed match", "", cookie(signed), "", url.Values{"csrf_token": {signed}}, http.StatusUnauthorized},
		{"no key, mismatch", "", cookie("value"), "", url.Values{"csrf_token": {"other"}}, http.StatusForbidden},
		{"no key, prefix", "", cookie("value"), "", url.Values{"csrf_token": {"valu"}}, http.StatusForbidden},
		{"no key, no field", "", cookie("value"), "", url.Values{}, http.StatusForbidden},
		{"no key, field in the query only", "", cookie("value"), "?csrf_token=value", url.Values{}, http.StatusForbidden},
		{"no key, no cookie", "", nil, "", url.Values{"csrf_token": {"value"}}, http.StatusForbidden},
		{"no key, both empty", "", cookie(""), "", url.Values{"csrf_token": {""}}, http.StatusForbidden},
		{"key, match", adminMasterKey, cookie(signed), "", url.Values{"csrf_token": {signed}}, http.StatusUnauthorized},
		{"key, mismatch", adminMasterKey, cookie(signed), "", url.Values{"csrf_token": {otherKey}}, http.StatusForbidden},
		{"key, no field", adminMasterKey, cookie(signed), "", url.Values{}, http.StatusForbidden},
		{"key, unsigned match", adminMasterKey, cookie("value"), "", url.Values{"csrf_token": {"value"}}, http.StatusForbidden},
		{"key, another key's match", adminMasterKey, cookie(otherKey), "", url.Values{"csrf_token": {otherKey}}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/admin/login/"+tt.query, strings.NewReader(tt.form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.cookie != nil {
				request.AddCookie(tt.cookie)
			}
			response := httptest.NewRecorder()
			buildKeyedAdminHandler(t, tt.key).ServeHTTP(response, request)
			if response.Code != tt.want {
				t.Fatalf("login = %d, want %d", response.Code, tt.want)
			}
		})
	}
}

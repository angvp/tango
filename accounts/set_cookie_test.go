package accounts_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
)

const preSessionCookie = "tango_account_pre_session_csrf"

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

// TestSetCookieHeadersAreExact pins every attribute of every cookie accounts
// sets or expires; a browser holding one from an earlier release depends on
// them.
func TestSetCookieHeadersAreExact(t *testing.T) {
	const session = `=[\w-]{43}; Path=/; Expires=\w{3}, \d\d \w{3} \d{4} \d\d:\d\d:\d\d GMT`
	send := func(handler http.Handler, method, path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
		return response
	}
	register := func(t *testing.T, handler http.Handler) *httptest.ResponseRecorder {
		return postRegister(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	}
	tests := []struct {
		name, cookie string
		opts         []accounts.Option
		send         func(t *testing.T, handler http.Handler) *httptest.ResponseRecorder
		// want is the header up to HttpOnly, as a regular expression.
		want string
	}{
		{"login form", preSessionCookie, nil, func(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
			return send(h, http.MethodGet, "/accounts/login/")
		}, `=[\w-]{43}; Path=/accounts/`},
		{"register form", preSessionCookie, nil, func(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
			return send(h, http.MethodGet, "/accounts/register/")
		}, `=[\w-]{43}; Path=/accounts/`},
		{"register", "tango_account_session", nil, register, session},
		{"login under a custom name", "my_session", []accounts.Option{accounts.WithSessionCookieName("my_session")}, func(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
			register(t, h)
			return postLogin(t, h, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
		}, session},
		{"logout", "tango_account_session", nil, func(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
			request := httptest.NewRequest(http.MethodPost, "/accounts/logout/", nil)
			request.AddCookie(&http.Cookie{Name: "tango_account_session", Value: "any"})
			response := httptest.NewRecorder()
			h.ServeHTTP(response, request)
			return response
		}, `=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=0`},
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
				handler, _ := buildRegisterTestHandler(t, tt.opts...)
				line := setCookieLine(t, tt.send(t, scheme.wrap(handler)), tt.cookie)
				want := "^" + tt.cookie + tt.want + "; HttpOnly" + scheme.secure + "; SameSite=Lax$"
				if !regexp.MustCompile(want).MatchString(line) {
					t.Fatalf("Set-Cookie = %q\nwant match %q", line, want)
				}
			})
		}
	}
}

func TestSessionCookieExpiresWithTheSession(t *testing.T) {
	handler, _ := buildRegisterTestHandler(t)
	const lifetime = 30 * 24 * time.Hour
	before := time.Now().Truncate(time.Second)
	response := postRegister(t, handler, url.Values{"email": {"tara@example.com"}, "password": {"correct-password"}})
	cookie := findCookie(response, "tango_account_session")
	if cookie == nil {
		t.Fatal("register set no session cookie")
	}
	if cookie.Expires.Before(before.Add(lifetime)) || cookie.Expires.After(time.Now().Add(lifetime)) {
		t.Fatalf("Expires = %v, want 30 days after %v", cookie.Expires, before)
	}
}

// signedPreSessionValue is a pre-session cookie value issued by an app keyed
// with key.
func signedPreSessionValue(t *testing.T, key tango.Secret) string {
	t.Helper()
	return fetchLoginCSRF(t, buildKeyedHandler(t, key)).Value
}

func TestLoginFormKeepsAValidCookieAndReplacesAnInvalidOne(t *testing.T) {
	signed := signedPreSessionValue(t, testMasterKey)
	otherKey := signedPreSessionValue(t, "another-master-key-of-thirty-two-bytes!")
	tests := []struct {
		name  string
		key   tango.Secret
		value string
		kept  bool
	}{
		{"no key, any value", "", "an-old-value", true},
		{"no key, signed value", "", signed, true},
		{"no key, empty value", "", "", false},
		{"key, signed value", testMasterKey, signed, true},
		{"key, unsigned value", testMasterKey, "an-old-value", false},
		{"key, another key's value", testMasterKey, otherKey, false},
		{"key, empty value", testMasterKey, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/accounts/login/", nil)
			request.AddCookie(&http.Cookie{Name: preSessionCookie, Value: tt.value})
			response := httptest.NewRecorder()
			buildKeyedHandler(t, tt.key).ServeHTTP(response, request)
			token := tt.value
			line := setCookieLine(t, response, preSessionCookie)
			if tt.kept != (line == "") {
				t.Fatalf("Set-Cookie = %q, want the cookie kept: %v", line, tt.kept)
			}
			if !tt.kept {
				token, _, _ = strings.Cut(strings.TrimPrefix(line, preSessionCookie+"="), ";")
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
func TestPreSessionCSRFAcceptsOnlyTheCookiesOwnValue(t *testing.T) {
	signed := signedPreSessionValue(t, testMasterKey)
	otherKey := signedPreSessionValue(t, "another-master-key-of-thirty-two-bytes!")
	cookie := func(value string) *http.Cookie {
		return &http.Cookie{Name: preSessionCookie, Value: value}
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
		{"key, match", testMasterKey, cookie(signed), "", url.Values{"csrf_token": {signed}}, http.StatusUnauthorized},
		{"key, mismatch", testMasterKey, cookie(signed), "", url.Values{"csrf_token": {otherKey}}, http.StatusForbidden},
		{"key, no field", testMasterKey, cookie(signed), "", url.Values{}, http.StatusForbidden},
		{"key, unsigned match", testMasterKey, cookie("value"), "", url.Values{"csrf_token": {"value"}}, http.StatusForbidden},
		{"key, another key's match", testMasterKey, cookie(otherKey), "", url.Values{"csrf_token": {otherKey}}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/accounts/login/"+tt.query, strings.NewReader(tt.form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.cookie != nil {
				request.AddCookie(tt.cookie)
			}
			response := httptest.NewRecorder()
			buildKeyedHandler(t, tt.key).ServeHTTP(response, request)
			if response.Code != tt.want {
				t.Fatalf("login = %d, want %d", response.Code, tt.want)
			}
		})
	}
}

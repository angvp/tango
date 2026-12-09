package accounts_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/auth"
)

// buildSessionsHandler installs accounts beside the host routes a "your
// sessions" page is made of: list, revoke one and revoke the others.
func buildSessionsHandler(t *testing.T) http.Handler {
	t.Helper()
	_, store := migratedAccountsDB(t)
	host := tango.NewApp("host", func(registry *tango.Registry) error {
		return registry.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodGet, "/sessions/", func(ctx *tango.Context) error {
				infos, ok, err := accounts.ListSessions(ctx, store, accounts.DefaultSessionCookieName)
				if err != nil {
					return err
				}
				if !ok {
					return ctx.JSON(http.StatusUnauthorized, map[string]string{"error": "login"})
				}
				return ctx.JSON(http.StatusOK, infos)
			}),
			tango.Path(http.MethodPost, "/sessions/revoke/", func(ctx *tango.Context) error {
				err := accounts.RevokeSession(ctx, store, accounts.DefaultSessionCookieName, ctx.Request().PostFormValue("key"))
				switch {
				case err == nil:
					return ctx.JSON(http.StatusOK, map[string]string{"ok": "1"})
				case err == accounts.ErrNotLoggedIn:
					return ctx.JSON(http.StatusUnauthorized, map[string]string{"error": "login"})
				default:
					return ctx.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
				}
			}),
			tango.Path(http.MethodPost, "/sessions/revoke-others/", func(ctx *tango.Context) error {
				n, err := accounts.RevokeOtherSessions(ctx, store, accounts.DefaultSessionCookieName)
				if err != nil {
					return ctx.JSON(http.StatusUnauthorized, map[string]string{"error": err.Error()})
				}
				return ctx.JSON(http.StatusOK, map[string]int{"removed": n})
			}),
		})
	})
	registry := tango.NewRegistry()
	for _, app := range []tango.App{host, accounts.New(store)} {
		if err := registry.Register(app); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatalf("run registration: %v", err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	return handler
}

func sessionsRequest(handler http.Handler, method, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	request := httptest.NewRequest(method, path, body)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func loginCookie(t *testing.T, handler http.Handler, email string) *http.Cookie {
	t.Helper()
	response := postLogin(t, handler, url.Values{"email": {email}, "password": {"correct-password"}})
	return sessionCookieFrom(t, response)
}

func TestAccountSessionsListAndRevoke(t *testing.T) {
	handler := buildSessionsHandler(t)
	registerAccount(t, handler, "tara@example.com", "correct-password")
	registerAccount(t, handler, "omar@example.com", "correct-password")
	laptop := loginCookie(t, handler, "tara@example.com")
	phone := loginCookie(t, handler, "tara@example.com")
	omar := loginCookie(t, handler, "omar@example.com")

	list := sessionsRequest(handler, http.MethodGet, "/sessions/", nil, laptop)
	var infos []auth.SessionInfo
	if err := json.Unmarshal(list.Body.Bytes(), &infos); err != nil || len(infos) < 2 {
		t.Fatalf("list = %d %s (%v)", list.Code, list.Body.String(), err)
	}
	for _, cookie := range []*http.Cookie{laptop, phone, omar} {
		if strings.Contains(list.Body.String(), cookie.Value) {
			t.Fatal("the listing exposes a session cookie")
		}
	}
	current, other := -1, -1
	for i, info := range infos {
		if info.Current {
			current = i
		} else {
			other = i
		}
	}
	if current < 0 || other < 0 {
		t.Fatalf("want one current and one other session in %+v", infos)
	}

	omarKey := listKey(t, sessionsRequest(handler, http.MethodGet, "/sessions/", nil, omar))
	denied := sessionsRequest(handler, http.MethodPost, "/sessions/revoke/", url.Values{"key": {omarKey}}, laptop)
	if denied.Code != http.StatusNotFound {
		t.Fatalf("revoking another account's session = %d, want 404", denied.Code)
	}

	revoke := sessionsRequest(handler, http.MethodPost, "/sessions/revoke/", url.Values{"key": {fmt.Sprint(infos[other].Key)}}, laptop)
	if revoke.Code != http.StatusOK {
		t.Fatalf("revoke own = %d %s", revoke.Code, revoke.Body.String())
	}
	if got := sessionsRequest(handler, http.MethodGet, "/sessions/", nil, phone); got.Code != http.StatusUnauthorized {
		t.Fatalf("the revoked session still works: %d", got.Code)
	}
	if got := sessionsRequest(handler, http.MethodGet, "/sessions/", nil, omar); got.Code != http.StatusOK {
		t.Fatalf("another account's session was affected: %d", got.Code)
	}
}

func listKey(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var infos []auth.SessionInfo
	if err := json.Unmarshal(response.Body.Bytes(), &infos); err != nil || len(infos) == 0 {
		t.Fatalf("list = %d %s (%v)", response.Code, response.Body.String(), err)
	}
	return fmt.Sprint(infos[0].Key)
}

func TestAccountRevokeOtherSessionsKeepsTheCurrentOne(t *testing.T) {
	handler := buildSessionsHandler(t)
	registerAccount(t, handler, "tara@example.com", "correct-password")
	first := loginCookie(t, handler, "tara@example.com")
	second := loginCookie(t, handler, "tara@example.com")
	third := loginCookie(t, handler, "tara@example.com")

	// Registering signs the account in, so four sessions exist: that one and
	// the three logins. Three are not the second login's.
	response := sessionsRequest(handler, http.MethodPost, "/sessions/revoke-others/", nil, second)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"removed":3`) {
		t.Fatalf("revoke others = %d %s", response.Code, response.Body.String())
	}
	for name, want := range map[string]struct {
		cookie *http.Cookie
		code   int
	}{"first": {first, http.StatusUnauthorized}, "second": {second, http.StatusOK}, "third": {third, http.StatusUnauthorized}} {
		if got := sessionsRequest(handler, http.MethodGet, "/sessions/", nil, want.cookie); got.Code != want.code {
			t.Errorf("%s session: %d, want %d", name, got.Code, want.code)
		}
	}
}

func TestAccountSessionsNeedALogin(t *testing.T) {
	handler := buildSessionsHandler(t)
	if got := sessionsRequest(handler, http.MethodGet, "/sessions/", nil, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("list without a session = %d, want 401", got.Code)
	}
	if got := sessionsRequest(handler, http.MethodPost, "/sessions/revoke/", url.Values{"key": {"1"}}, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoke without a session = %d, want 401", got.Code)
	}
	if got := sessionsRequest(handler, http.MethodPost, "/sessions/revoke-others/", nil, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoke others without a session = %d, want 401", got.Code)
	}
}

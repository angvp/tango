package tangotest_test

import (
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/csrf"
	"github.com/angvp/tango/tangotest"
)

func site(t *testing.T, protect tango.Middleware) http.Handler {
	t.Helper()
	routes := tango.URLs{
		tango.Path(http.MethodGet, "/form/", func(ctx *tango.Context) error {
			return ctx.JSON(200, "the form")
		}),
		tango.Path(http.MethodPost, "/form/", func(ctx *tango.Context) error {
			if err := ctx.Request().ParseForm(); err != nil {
				return err
			}
			return ctx.Redirect("/done/?title=" + url.QueryEscape(ctx.Request().PostForm.Get("title")))
		}),
		tango.Path(http.MethodGet, "/missing/", func(*tango.Context) error {
			return &tango.Error{Status: 422, Message: "check the form", Code: "invalid", Fields: map[string]string{"title": "is required"}}
		}),
	}
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{tango.NewApp("books", func(r *tango.Registry) error {
		return r.Routes().Include("/", routes, tango.WithMiddleware(protect))
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestPostFormCarriesTheCSRFToken(t *testing.T) {
	client := tangotest.NewClient(t, site(t, csrf.Protect()))
	if response := client.Get("/form/"); response.StatusCode != 200 {
		t.Fatalf("GET status %d", response.StatusCode)
	}
	response := client.PostForm("/form/", url.Values{"title": {"Dune"}})
	if response.StatusCode != http.StatusFound {
		t.Fatalf("POST status %d", response.StatusCode)
	}
	if got := response.Header.Get("Location"); got != "/done/?title=Dune" {
		t.Fatalf("Location = %q; the redirect was followed or changed", got)
	}
}

func TestARenamedCookie(t *testing.T) {
	client := tangotest.NewClient(t, site(t, csrf.Protect(csrf.WithCookieName("guard"))), tangotest.CSRFCookie("guard"))
	client.Get("/form/")
	if response := client.PostForm("/form/", url.Values{"title": {"Dune"}}); response.StatusCode != http.StatusFound {
		t.Fatalf("POST status %d", response.StatusCode)
	}
}

func TestNoCookieStillFails(t *testing.T) {
	client := tangotest.NewClient(t, site(t, csrf.Protect()))
	response := client.PostForm("/form/", url.Values{"title": {"Dune"}})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without a cookie: status %d", response.StatusCode)
	}
}

func TestTheFormsOwnTokenIsKept(t *testing.T) {
	client := tangotest.NewClient(t, site(t, csrf.Protect()))
	client.Get("/form/")
	response := client.PostForm("/form/", url.Values{"title": {"Dune"}, csrf.FieldName: {"forged"}})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("a wrong token was replaced: status %d", response.StatusCode)
	}
}

func TestErrorBodyHelper(t *testing.T) {
	client := tangotest.NewClient(t, site(t, csrf.Protect()))
	response := client.Get("/missing/")
	body := tangotest.ReadErrorBody(t, response)
	if response.StatusCode != 422 || body.Error != "check the form" || body.Code != "invalid" || body.Fields["title"] != "is required" {
		t.Fatalf("status %d, body %+v", response.StatusCode, body)
	}
	if rest, _ := io.ReadAll(response.Body); len(rest) != 0 {
		t.Fatal("body not consumed")
	}
}

func TestScopedCSRFCookiePath(t *testing.T) {
	inner := site(t, csrf.Protect())
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/form/" {
			http.SetCookie(w, &http.Cookie{Name: "tango_csrf", Value: "scoped-token", Path: "/form"})
			w.WriteHeader(http.StatusOK)
			return
		}
		inner.ServeHTTP(w, r)
	})
	client := tangotest.NewClient(t, handler)
	client.Get("/form/")
	if response := client.PostForm("/form/", url.Values{"title": {"Dune"}}); response.StatusCode != http.StatusFound {
		t.Fatalf("POST with scoped cookie path: status %d", response.StatusCode)
	}
}

package admin_test

import (
	"errors"
	"html"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
)

const movedRoot = "/internal/back-office/"

var pageLink = regexp.MustCompile(`(?:href|src|action|hx-get|data-[a-z-]*url)="([^"#]+)`)

// defaultPath is the default root itself, not a file such as admin.<hash>.css.
var defaultPath = regexp.MustCompile(`(?:/|%2F)admin(?:[/"?;%]|$)`)

// assertMoved fails when anything in response still names the default path.
func assertMoved(t *testing.T, label string, response *httptest.ResponseRecorder) {
	t.Helper()
	for name, values := range response.Header() {
		for _, value := range values {
			if defaultPath.MatchString(value) {
				t.Errorf("%s: header %s = %q names /admin", label, name, value)
			}
		}
	}
	isHTML := strings.HasPrefix(response.Header().Get("Content-Type"), "text/html")
	if body := response.Body.String(); isHTML {
		if at := defaultPath.FindStringIndex(body); at != nil {
			t.Errorf("%s: the page names /admin: …%s…", label, body[max(0, at[0]-60):min(len(body), at[1]+60)])
		}
	}
	if got := response.Header().Get("X-Robots-Tag"); got != "noindex" {
		t.Errorf("%s: X-Robots-Tag = %q, want noindex", label, got)
	}
}

func TestWithPathMovesEveryPageLinkCookieAndRedirect(t *testing.T) {
	handler := newHistoryFixture(t, admin.Options{
		ListDisplay: []string{"Title"}, Search: []string{"Title"}, Sortable: []string{"Title"}, BulkDelete: true,
		Filters: []string{"HistoryOwner"}, Widgets: map[string]admin.Widget{"Body": admin.Markdown(), "Settings": admin.JSON()},
	}, admin.WithPath(movedRoot)).handler

	queue := []string{movedRoot, strings.TrimSuffix(movedRoot, "/"), movedRoot + "login/", movedRoot + "nothing/7/"}
	seen := map[string]bool{}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		if seen[path] {
			continue
		}
		seen[path] = true
		response := doRequest(t, handler, http.MethodGet, path, nil)
		if response.Code == http.StatusNotFound && path != movedRoot+"nothing/7/" {
			t.Errorf("GET %s, linked from the admin, is a 404", path)
			continue
		}
		if response.Code >= http.StatusInternalServerError {
			t.Errorf("GET %s = %d", path, response.Code)
		}
		if response.Code != http.StatusNotFound {
			assertMoved(t, "GET "+path, response)
		}
		if location := response.Header().Get("Location"); location != "" {
			queue = append(queue, location)
		}
		if !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
			continue
		}
		base, err := url.Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pageLink.FindAllStringSubmatch(response.Body.String(), -1) {
			target, err := base.Parse(html.UnescapeString(match[1]))
			if err != nil {
				t.Fatalf("%s links to %q: %v", path, match[1], err)
			}
			if !strings.HasPrefix(target.Path, movedRoot) {
				t.Errorf("%s links outside the admin: %s", path, target)
			}
			queue = append(queue, target.String())
		}
	}
	for _, want := range []string{"history_note/", "history_note/new/", "history_note/1/", "history_note/1/history/", "_history/"} {
		if !seen[movedRoot+want] {
			t.Errorf("no page links to %s%s", movedRoot, want)
		}
	}

	forms := []struct {
		path, field, value, location string
	}{
		{"theme/", "theme", "dark", movedRoot + "history_note/"},
		{"density/", "density", "compact", movedRoot + "history_note/"},
		{"messages/dismiss/", "", "", movedRoot + "history_note/#main"},
		{"history_owner/new/?next=" + url.QueryEscape(movedRoot+"history_note/new/"), "Name", "Eva", movedRoot + "history_note/new/"},
		{"history_note/delete-selected/", "pk", "1", movedRoot + "history_note/"},
		{"history_owner/1/delete/", "", "", movedRoot + "history_owner/"},
		{"logout/", "", "", movedRoot + "login/"},
	}
	for _, form := range forms {
		values := url.Values{"next": {movedRoot + "history_note/"}, "count": {"1"}}
		if form.field != "" {
			values.Set(form.field, form.value)
		}
		response := doRequest(t, handler, http.MethodPost, movedRoot+form.path, values)
		assertMoved(t, "POST "+form.path, response)
		if got := response.Header().Get("Location"); got != form.location {
			t.Errorf("POST %s: status %d, Location %q, want %q", form.path, response.Code, got, form.location)
		}
	}
}

func TestWithPathLeavesNothingAtTheDefaultPath(t *testing.T) {
	handler, _ := buildProductAdminWithOptions(t, admin.Options{}, admin.WithPath(movedRoot))
	missing := doRequest(t, handler, http.MethodGet, "/no-such-page/", nil)
	for _, path := range []string{"/admin", "/admin/", "/admin/login/", "/admin/crud_product/"} {
		response := doRequest(t, handler, http.MethodGet, path, nil)
		if response.Code != http.StatusNotFound || response.Body.String() != missing.Body.String() {
			t.Errorf("GET %s = %d %q, want the application's own 404", path, response.Code, response.Body.String())
		}
	}
}

func TestWithPathLogsInAndRefusesANextOutsideTheAdmin(t *testing.T) {
	handler, _ := pagesHandlerWith(t, []admin.Option{admin.WithPath(movedRoot)})
	for next, want := range map[string]string{
		movedRoot + "admin_shell_user/": movedRoot + "admin_shell_user/",
		"/admin/admin_shell_user/":      movedRoot,
		"https://evil.example/":         movedRoot,
	} {
		form := performAdminRequest(handler, http.MethodGet, movedRoot+"login/", nil)
		cookies := form.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Path != movedRoot+"login/" {
			t.Fatalf("login form cookies = %v, want one scoped to the login page", cookies)
		}
		token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(form.Body.String())
		values := url.Values{"csrf_token": {token[1]}, "username": {"admin"}, "password": {"secret"}, "next": {next}}
		request := httptest.NewRequest(http.MethodPost, movedRoot+"login/", strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.AddCookie(cookies[0])
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if got := response.Header().Get("Location"); got != want {
			t.Errorf("login with next=%q goes to %q (status %d), want %q", next, got, response.Code, want)
		}
	}

	anonymous := performAdminRequest(handler, http.MethodGet, movedRoot+"admin_shell_user/", nil)
	if got, want := anonymous.Header().Get("Location"), movedRoot+"login/?next="+url.QueryEscape(movedRoot+"admin_shell_user/"); got != want {
		t.Errorf("a signed-out request goes to %q, want %q", got, want)
	}
}

func TestURLFollowsTheAdmin(t *testing.T) {
	page := admin.Page{Path: "stock", Title: "Stock", Nav: true, View: func(ctx *tango.Context) error {
		return admin.RenderPage(ctx, "Stock", template.HTML(strings.Join([]string{
			admin.URL(ctx.Context()), admin.URL(ctx.Context(), "stock"), admin.URL(ctx.Context(), "book", "a/b", "delete"),
		}, " ")))
	}}
	for root, options := range map[string][]admin.Option{
		"/admin/": nil,
		movedRoot: {admin.WithPath(movedRoot)},
	} {
		handler, _ := pagesHandlerWith(t, options, page)
		cookie := loginAt(t, handler, root)
		body := performAdminRequest(handler, http.MethodGet, root+"stock/", cookie).Body.String()
		if want := root + " " + root + "stock/ " + root + "book/a%2Fb/delete/"; !strings.Contains(body, want) {
			t.Errorf("at %s the page does not hold %q", root, want)
		}
	}
	if got := admin.URL(t.Context(), "stock"); got != "/admin/stock/" {
		t.Errorf("outside a request URL = %q", got)
	}
}

func loginAt(t *testing.T, handler http.Handler, root string) *http.Cookie {
	t.Helper()
	form := performAdminRequest(handler, http.MethodGet, root+"login/", nil)
	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(form.Body.String())
	values := url.Values{"csrf_token": {token[1]}, "username": {"admin"}, "password": {"secret"}}
	request := httptest.NewRequest(http.MethodPost, root+"login/", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(form.Result().Cookies()[0])
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "tango_admin_session" {
			return cookie
		}
	}
	t.Fatalf("login at %s = %d, no session", root, response.Code)
	return nil
}

func pathConfig(t *testing.T, hostRoute string, options ...admin.Option) tango.Config {
	t.Helper()
	_, store := migratedAdminDB(t, tango.NewRegistry())
	host := tango.NewApp("host", func(registry *tango.Registry) error {
		return registry.Routes().Include("/", tango.URLs{tango.Path(http.MethodGet, hostRoute, func(ctx *tango.Context) error { return nil })})
	})
	return tango.Config{InstalledApps: []tango.App{host, admin.New(store, options...)}}
}

func TestCheckReportsAPathTheAdminCannotUse(t *testing.T) {
	for _, bad := range []string{"/", "//", "//evil.example/", "/a//b/", "/../", "/a/./b/", "/.hidden/", "/a b/", "/{id}/", "/*", "/a?b/", "/a#b/", "/a%2Fb/", `/a\b/`, "/café/", " /panel/", "https://example.com/"} {
		err := tango.Check(pathConfig(t, "/", admin.WithPath(bad)))
		if !errors.Is(err, admin.ErrInvalidPath) || !strings.Contains(err.Error(), "WithPath") {
			t.Errorf("WithPath(%q): check = %v, want ErrInvalidPath naming WithPath", bad, err)
		}
	}
	for _, good := range []string{"/panel/", "panel", "/panel", "panel/", "/internal/panel/", "/Panel_7-x.y~z/"} {
		if err := tango.Check(pathConfig(t, "/", admin.WithPath(good))); err != nil {
			t.Errorf("WithPath(%q): check = %v", good, err)
		}
	}
}

func TestCheckReportsAnotherAppUnderTheAdminPath(t *testing.T) {
	for _, tt := range []struct {
		route   string
		options []admin.Option
		fails   bool
	}{
		{"/panel/", []admin.Option{admin.WithPath("/panel/")}, true},
		{"/panel", []admin.Option{admin.WithPath("/panel/")}, true},
		{"/panel/reports/{id}/", []admin.Option{admin.WithPath("/panel/")}, true},
		{"/panels/", []admin.Option{admin.WithPath("/panel/")}, false},
		{"/{slug}/", []admin.Option{admin.WithPath("/panel/")}, false},
		{"/admin/reports/", []admin.Option{admin.WithPath("/panel/")}, false},
		// A host that never asked for a path is checked as it always was.
		{"/admin/reports/", nil, false},
	} {
		err := tango.Check(pathConfig(t, tt.route, tt.options...))
		if (err != nil) != tt.fails {
			t.Errorf("a host route %s: check = %v, want a failure: %v", tt.route, err, tt.fails)
		}
		if err != nil && !strings.Contains(err.Error(), tt.route) {
			t.Errorf("the finding does not name %s: %v", tt.route, err)
		}
	}
}

func TestCheckWarnsOfAnEmptyPath(t *testing.T) {
	for want, options := range map[bool][]admin.Option{true: {admin.WithPath("")}, false: nil} {
		var out strings.Builder
		if err := tango.CheckTo(pathConfig(t, "/", options...), &out); err != nil {
			t.Fatalf("an empty path must not fail the check: %v", err)
		}
		if got := strings.Contains(out.String(), "admin.WithPath"); got != want {
			t.Errorf("warned = %v, want %v; output %q", got, want, out.String())
		}
	}
	handler, _ := buildProductAdminWithOptions(t, admin.Options{}, admin.WithPath(""))
	response := doRequest(t, handler, http.MethodGet, "/admin/crud_product/", nil)
	if response.Code != http.StatusOK || response.Header().Get("X-Robots-Tag") != "" {
		t.Errorf("an empty path: GET /admin/ page = %d, X-Robots-Tag %q; want the default admin unchanged", response.Code, response.Header().Get("X-Robots-Tag"))
	}
}

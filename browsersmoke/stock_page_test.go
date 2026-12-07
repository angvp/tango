package browsersmoke_test

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/angvp/tango"
	"github.com/angvp/tango/admin"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/internal/migrationtest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/testdb"
)

// stockAssets are the fixture's vendored htmx and Alpine (CSP build) files and
// its own script and stylesheet, served from the site's own origin. See
// testdata/stock/README.md for versions and sources.
//
//go:embed testdata/stock/*.js testdata/stock/*.css
var stockAssets embed.FS

// stockAssetPrefix is where the host serves the fixture's files. It is a host
// route outside the admin, on the same origin, so 'self' allows them.
const stockAssetPrefix = "/static/stock/"

// stockBook is one row of the fixture's in-memory catalogue.
type stockBook struct {
	ID      int
	Title   string
	InStock bool
}

// stockShelf is the Stock page's data. It lives in memory: the fixture
// proves the page's wiring under the admin's policy, not persistence.
type stockShelf struct {
	mu    sync.Mutex
	books []stockBook
}

func newStockShelf() *stockShelf {
	return &stockShelf{books: []stockBook{
		{ID: 1, Title: "Dune", InStock: true},
		{ID: 2, Title: "Neuromancer", InStock: true},
		{ID: 3, Title: "Solaris", InStock: false},
		{ID: 4, Title: "Hyperion", InStock: true},
	}}
}

// matching returns copies of the books whose title contains query, ignoring
// case.
func (s *stockShelf) matching(query string) []stockBook {
	s.mu.Lock()
	defer s.mu.Unlock()
	needle := strings.ToLower(strings.TrimSpace(query))
	var found []stockBook
	for _, book := range s.books {
		if strings.Contains(strings.ToLower(book.Title), needle) {
			found = append(found, book)
		}
	}
	return found
}

// toggle flips one book's InStock and returns its new state.
func (s *stockShelf) toggle(id int) (stockBook, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.books, func(b stockBook) bool { return b.ID == id })
	if i < 0 {
		return stockBook{}, false
	}
	updated := s.books[i]
	updated.InStock = !updated.InStock
	s.books = slices.Concat(s.books[:i], []stockBook{updated}, s.books[i+1:])
	return updated, true
}

// stockRow is what one row needs: the book and the session's CSRF token.
type stockRow struct {
	stockBook
	CSRF string
}

type stockPageData struct {
	Query      string
	Rows       []stockRow
	HTMXConfig string
	Assets     string
}

// stockTemplates are the page body, the rows fragment and one row. With
// JavaScript off, the search is a plain GET form and each toggle a plain POST
// form; htmx swaps the rows or one row when it is there, and Alpine adds the
// "only out of stock" filter and the selection count.
var stockTemplates = template.Must(template.New("page").Parse(`
<link rel="stylesheet" href="{{.Assets}}stock.css">
<meta name="htmx-config" content="{{.HTMXConfig}}">
<div x-data="stockFilter">
  <form id="stock-search" method="get" action="/admin/stock/"
        hx-get="/admin/stock/" hx-trigger="submit, input delay:200ms" hx-target="#stock-rows" hx-swap="outerHTML">
    <label for="stock-q">Title</label>
    <input id="stock-q" name="q" value="{{.Query}}" class="input">
    <button id="stock-search-submit" type="submit" class="btn-primary">Search</button>
  </form>
  <p id="stock-controls" hidden x-bind:hidden="controlsHidden">
    <button id="only-out" type="button" class="btn-secondary" x-on:click="toggleOnlyOut" x-text="onlyOutLabel">Only out of stock</button>
    <span id="selected-count" x-text="selected">0</span> selected
  </p>
  <table id="stock-table" x-bind:class="tableClass" x-on:change="recount" x-on:htmx:after-swap="recount">
    <thead><tr><th scope="col">Select</th><th scope="col">Title</th><th scope="col">State</th><th scope="col">Change</th></tr></thead>
    {{template "rows" .Rows}}
  </table>
</div>
<script src="{{.Assets}}stock.js" defer></script>
<script src="{{.Assets}}htmx-2.0.11.min.js" defer></script>
<script src="{{.Assets}}alpine-csp-3.17.6.min.js" defer></script>
{{define "rows"}}<tbody id="stock-rows">{{range .}}{{template "row" .}}{{end}}</tbody>{{end}}
{{define "row"}}<tr id="book-{{.ID}}" data-in-stock="{{.InStock}}">
  <td><input type="checkbox" data-stock-select aria-label="Select {{.Title}}"></td>
  <td>{{.Title}}</td>
  <td class="stock-state">{{if .InStock}}In stock{{else}}Out of stock{{end}}</td>
  <td><form method="post" action="/admin/stock/" hx-post="/admin/stock/" hx-target="closest tr" hx-swap="outerHTML">
    <input type="hidden" name="csrf_token" value="{{.CSRF}}">
    <input type="hidden" name="book" value="{{.ID}}">
    <button type="submit" class="btn-secondary" data-toggle="{{.ID}}">{{if .InStock}}Mark out of stock{{else}}Mark in stock{{end}}</button>
  </form></td>
</tr>{{end}}`))

// stockPage is the fixture's Admin page View.
func stockPage(shelf *stockShelf) tango.View {
	return func(ctx *tango.Context) error {
		if ctx.Request().Method == http.MethodPost {
			return toggleStock(ctx, shelf)
		}
		query := ctx.Query("q")
		rows := stockRows(shelf.matching(query), admin.CSRFToken(ctx))
		if ctx.Request().Header.Get("HX-Request") == "true" {
			return writeFragment(ctx, "rows", rows)
		}
		config, err := json.Marshal(map[string]any{
			"allowEval":        false,
			"allowScriptTags":  false,
			"inlineStyleNonce": tango.CSPNonce(ctx.Context()),
		})
		if err != nil {
			return err
		}
		var body bytes.Buffer
		data := stockPageData{Query: query, Rows: rows, HTMXConfig: string(config), Assets: stockAssetPrefix}
		if err := stockTemplates.ExecuteTemplate(&body, "page", data); err != nil {
			return err
		}
		return admin.RenderPage(ctx, "Stock", template.HTML(body.String()))
	}
}

// toggleStock flips one book. An HTMX request gets the new row; a form post
// is redirected back to the page.
func toggleStock(ctx *tango.Context, shelf *stockShelf) error {
	if err := ctx.Request().ParseForm(); err != nil {
		return err
	}
	id, err := strconv.Atoi(ctx.Request().PostForm.Get("book"))
	if err != nil {
		http.Error(ctx.ResponseWriter(), "unknown book", http.StatusBadRequest)
		return nil
	}
	book, ok := shelf.toggle(id)
	if !ok {
		http.Error(ctx.ResponseWriter(), "unknown book", http.StatusBadRequest)
		return nil
	}
	if ctx.Request().Header.Get("HX-Request") == "true" {
		return writeFragment(ctx, "row", stockRow{stockBook: book, CSRF: admin.CSRFToken(ctx)})
	}
	return ctx.Redirect("/admin/stock/")
}

func stockRows(books []stockBook, csrf string) []stockRow {
	rows := make([]stockRow, 0, len(books))
	for _, book := range books {
		rows = append(rows, stockRow{stockBook: book, CSRF: csrf})
	}
	return rows
}

func writeFragment(ctx *tango.Context, name string, data any) error {
	ctx.ResponseWriter().Header().Set("Content-Type", "text/html; charset=utf-8")
	return stockTemplates.ExecuteTemplate(ctx.ResponseWriter(), name, data)
}

// serveStockAsset serves one embedded fixture file.
func serveStockAsset(ctx *tango.Context) error {
	name := path.Base(ctx.Param("name"))
	content, err := stockAssets.ReadFile("testdata/stock/" + name)
	if err != nil {
		http.NotFound(ctx.ResponseWriter(), ctx.Request())
		return nil
	}
	contentType := "text/javascript; charset=utf-8"
	if strings.HasSuffix(name, ".css") {
		contentType = "text/css; charset=utf-8"
	}
	ctx.ResponseWriter().Header().Set("Content-Type", contentType)
	_, err = ctx.ResponseWriter().Write(content)
	return err
}

// stockSite is a host with the Stock Admin page under admin.ContentSecurityPolicy
// and the strict reference policy elsewhere.
// stockSite returns the Stock host's handler and a function that expires
// every admin session it has stored.
func stockSite(t *testing.T) (http.Handler, func()) {
	t.Helper()
	models := model.NewRegistry()
	for _, value := range []any{admin.AdminUser{}, admin.AdminSession{}} {
		if err := models.Register(value); err != nil {
			t.Fatalf("register %T: %v", value, err)
		}
	}
	sqlDB, dialect := testdb.Open(t)
	migrationtest.Apply(t, sqlDB, dialect, models.All())
	store := db.NewStore(sqlDB, dialect)
	if err := admin.CreateAccount(context.Background(), store, smokeAdminUser, smokeAdminPassword); err != nil {
		t.Fatalf("seed admin account: %v", err)
	}

	shelf := newStockShelf()
	host := tango.NewApp("stockhost", func(r *tango.Registry) error {
		if err := admin.RegisterPage(r, admin.Page{Path: "stock", Title: "Stock", Nav: true, View: stockPage(shelf)}); err != nil {
			return err
		}
		return r.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodGet, stockAssetPrefix+"{name}", serveStockAsset),
		})
	})
	config := tango.Config{
		InstalledApps: []tango.App{
			host,
			admin.New(store, admin.WithMiddleware(tango.SecurityHeaders(tango.WithContentSecurityPolicy(admin.ContentSecurityPolicy())))),
		},
		Middleware:      []tango.Middleware{tango.SecurityHeaders(tango.WithContentSecurityPolicy(strictReferencePolicy()))},
		MiddlewareScope: tango.MiddlewareScopeAll,
	}
	registry, err := tango.BuildRegistry(config)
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
	sessionMeta, ok := models.Get("AdminSession")
	if !ok {
		t.Fatal("AdminSession is not registered")
	}
	return handler, func() { expireAdminSessions(t, store, sessionMeta) }
}

// expireAdminSessions moves every stored admin session's expiry into the
// past and leaves the rows, so the browser keeps a cookie whose session the
// gate must refuse.
func expireAdminSessions(t *testing.T, store *db.Store, meta model.ModelMeta) {
	t.Helper()
	ctx := context.Background()
	var sessions []admin.AdminSession
	if err := store.List(ctx, meta, db.Query{}, &sessions); err != nil {
		t.Fatalf("list admin sessions: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("no admin session to expire: the browser is not signed in")
	}
	past := time.Now().UTC().Add(-time.Minute)
	for _, session := range sessions {
		expired := session
		expired.ExpiresAt = past
		if err := store.Update(ctx, meta, &expired); err != nil {
			t.Fatalf("expire admin session %d: %v", session.ID, err)
		}
	}
}

// browserOrSkip returns the browser to run, skipping the test when none is
// installed unless TANGO_REQUIRE_BROWSER=1.
func browserOrSkip(t *testing.T) string {
	t.Helper()
	binary := chromeBinary(t)
	if binary == "" {
		if os.Getenv("TANGO_REQUIRE_BROWSER") == "1" {
			t.Fatal("TANGO_REQUIRE_BROWSER=1 but no Chrome or Chromium was found; install one or set TANGO_BROWSER_PATH")
		}
		t.Skip("no Chrome or Chromium found locally; the stock page smoke did not run")
	}
	return binary
}

// Expressions the test reads from the page.
const (
	stockAlpineReady   = `(function () { var p = document.getElementById('stock-controls'); return !!p && !p.hidden; })()`
	stockRowCount      = `document.querySelectorAll('#stock-rows tr').length`
	stockVisibleTitles = `Array.from(document.querySelectorAll('#stock-rows tr')).filter(function (r) { return r.offsetParent !== null; }).map(function (r) { return r.cells[1].textContent.trim(); }).join(',')`
	stockMarkPage      = `(window.__stockPage = true, true)`
	stockSamePage      = `window.__stockPage === true`
	// stockButtonsStyled holds when the admin stylesheet styles the page's
	// buttons: a class it does not define leaves them as plain text.
	stockButtonsStyled = `['stock-search-submit', 'only-out'].every(function (id) { var b = getComputedStyle(document.getElementById(id)); return b.backgroundColor !== 'rgba(0, 0, 0, 0)' || parseFloat(b.borderTopWidth) > 0; })`
	stockOnLogin       = `location.pathname === '/admin/login/' && new URLSearchParams(location.search).get('next') === '/admin/stock/' && !!document.getElementById('field-password')`
)

// stockSessionCookie is the admin's session cookie name.
const stockSessionCookie = "tango_admin_session"

func stockState(id int) string {
	return `(function () { var c = document.querySelector('#book-` + strconv.Itoa(id) + ` .stock-state'); return c ? c.textContent.trim() : ''; })()`
}

// TestStockAdminPageWithHTMXAndAlpine proves the Stock Admin page in a real
// browser under admin.ContentSecurityPolicy: enhanced with htmx and Alpine's
// CSP build it searches and toggles without leaving the page and reports no
// violation; with JavaScript off the same tasks work by full page loads; and
// an HTMX request after the session ends lands on the login page with the
// Stock page as next.
func TestStockAdminPageWithHTMXAndAlpine(t *testing.T) {
	binary := browserOrSkip(t)
	reqs := &requestLog{}
	handler, expireSessions := stockSite(t)
	server := httptest.NewServer(reqs.wrap(handler))
	if got := withNoncePlaceholder(headerOf(t, server, "/admin/login/")); got != adminHeader {
		t.Fatalf("/admin/login/ Content-Security-Policy = %q, want %q", got, adminHeader)
	}
	s := startSmoke(t, binary, server, reqs)

	s.adminLogin()
	s.stockEnhanced()
	s.report()

	s.stockSessionExpires(expireSessions)
	s.adminLogin()
	s.stockSessionEnds()
	s.adminLogin()
	s.stockWithoutJavaScript()
	s.report()
}

// stockEnhanced runs the workflow with htmx and Alpine.
func (s *smoke) stockEnhanced() {
	s.t.Helper()
	s.visit("stock page", "/admin/stock/")
	s.check(s.waitUntil(settleTimeout, stockAlpineReady), "Alpine did not start: the stock controls stay hidden")
	s.check(s.eval(stockButtonsStyled), "the stock buttons have no admin button style: a class the admin stylesheet does not define")
	s.eval(stockMarkPage)

	s.run("stock search", chromedp.SendKeys("#stock-q", "dune"))
	s.check(s.waitUntil(settleTimeout, stockRowCount+` === 1 && document.querySelector('#book-1') !== null`), "the search did not narrow the rows to Dune")
	s.check(s.eval(stockSamePage), "the search left the page instead of swapping the rows")

	s.run("stock toggle", clickStable(`button[data-toggle="1"]`))
	s.check(s.waitUntil(settleTimeout, stockState(1)+` === 'Out of stock'`), "the toggle did not swap Dune's row")
	s.check(s.eval(stockSamePage), "the toggle left the page instead of swapping the row")

	s.eval(`(function () { var q = document.getElementById('stock-q'); q.value = ''; q.dispatchEvent(new Event('input', {bubbles: true})); return true; })()`)
	s.check(s.waitUntil(settleTimeout, stockRowCount+` === 4`), "clearing the search did not bring back every row")

	s.run("stock only out of stock", clickStable("#only-out"))
	s.check(s.waitUntil(settleTimeout, stockVisibleTitles+` === 'Dune,Solaris'`), "the Alpine filter did not hide the books in stock")
	s.run("stock show all", clickStable("#only-out"))
	s.check(s.waitUntil(settleTimeout, stockVisibleTitles+` === 'Dune,Neuromancer,Solaris,Hyperion'`), "the Alpine filter did not show every book again")

	s.run("stock select one", clickStable(`#book-2 input[data-stock-select]`))
	s.check(s.waitUntil(settleTimeout, `document.getElementById('selected-count').textContent.trim() === '1'`), "the selection count did not follow the checkbox")
	s.check(s.eval(stockSamePage), "the Alpine controls left the page")
}

// stockSessionExpires expires the browser's session on the server while its
// cookie stays, then sends an HTMX search: the gate must refuse the stale
// session the same way it refuses a missing one.
func (s *smoke) stockSessionExpires(expire func()) {
	s.t.Helper()
	s.visit("stock page before the session expires", "/admin/stock/")
	s.check(s.waitUntil(settleTimeout, stockAlpineReady), "Alpine did not start before the session expired")
	expire()
	s.check(s.hasSessionCookie(), "the session cookie is gone before the HTMX request; the expired-session case did not run")
	s.run("stock search with an expired session", chromedp.SendKeys("#stock-q", "sol"))
	s.check(s.waitUntil(settleTimeout, stockOnLogin),
		"an HTMX request with an expired session did not take the page to the login with the Stock page as next")
}

// hasSessionCookie reports whether the browser holds the admin session cookie.
func (s *smoke) hasSessionCookie() bool {
	s.t.Helper()
	var found bool
	s.run("read cookies", chromedp.Func(func(c context.Context, _ *chromedp.Target) error {
		cookies, err := chromedp.Call(c, network.GetCookies, network.GetCookiesParams{URLs: []string{s.base + "/admin/"}})
		if err != nil {
			return err
		}
		for _, cookie := range cookies.Cookies {
			if cookie.Name == stockSessionCookie && cookie.Value != "" {
				found = true
			}
		}
		return nil
	}))
	return found
}

// stockSessionEnds signs the browser out by dropping its cookies, then sends
// an HTMX search: the gate's HX-Redirect must take the whole page to the
// login, with the Stock page as next.
func (s *smoke) stockSessionEnds() {
	s.t.Helper()
	s.visit("stock page before the session ends", "/admin/stock/")
	s.check(s.waitUntil(settleTimeout, stockAlpineReady), "Alpine did not start before the session ended")
	s.run("stock session ends", chromedp.Func(func(c context.Context, _ *chromedp.Target) error {
		_, err := chromedp.Call(c, network.ClearBrowserCookies, cdp.Empty{})
		return err
	}))
	s.run("stock search without a session", chromedp.SendKeys("#stock-q", "sol"))
	s.check(s.waitUntil(settleTimeout, stockOnLogin),
		"an HTMX request without a session did not take the page to the login with the Stock page as next")
}

// stockWithoutJavaScript runs the same tasks with scripts disabled.
func (s *smoke) stockWithoutJavaScript() {
	s.t.Helper()
	s.run("disable JavaScript", chromedp.Func(func(c context.Context, _ *chromedp.Target) error {
		_, err := chromedp.Call(c, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true})
		return err
	}))
	defer s.run("enable JavaScript", chromedp.Func(func(c context.Context, _ *chromedp.Target) error {
		_, err := chromedp.Call(c, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: false})
		return err
	}))

	s.visit("stock page without JavaScript", "/admin/stock/")
	s.check(s.eval(`document.getElementById('stock-controls').hidden`), "the Alpine-only controls show without JavaScript")

	s.run("stock search without JavaScript",
		chromedp.SendKeys("#stock-q", "neuro"),
		clickStable("#stock-search-submit"),
		chromedp.WaitReady("#stock-rows"),
	)
	s.check(s.waitUntil(settleTimeout, `location.search === '?q=neuro' && `+stockRowCount+` === 1 && document.querySelector('#book-2') !== null`),
		"the search form did not load the page with only Neuromancer")

	s.run("stock toggle without JavaScript", clickStable(`button[data-toggle="2"]`))
	s.check(s.waitUntil(settleTimeout, `location.pathname === '/admin/stock/' && location.search === '' && `+stockState(2)+` === 'Out of stock'`),
		"the toggle form did not post and come back to the page with Neuromancer out of stock")
}

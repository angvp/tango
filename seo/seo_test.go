package seo_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango"
	"github.com/angvp/tango/seo"
)

func serve(h http.Handler, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func source(urls ...seo.URL) seo.Source {
	return func(context.Context) ([]seo.URL, error) { return urls, nil }
}

func TestSitemapListsAbsoluteURLsWithLastModAndAlternates(t *testing.T) {
	h := seo.Sitemap("https://example.com/", source(
		seo.URL{Path: "/", Alternates: []seo.Alternate{{Lang: "es", Path: "/"}, {Lang: "en", Path: "/en/"}}},
		seo.URL{Path: "/events/a&b", LastMod: time.Date(2026, 12, 5, 23, 30, 0, 0, time.FixedZone("x", -8*3600))},
	))
	w := serve(h, "/sitemap.xml")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("status %d, type %q", w.Code, w.Header().Get("Content-Type"))
	}
	body := w.Body.String()
	for _, want := range []string{
		`<loc>https://example.com/</loc>`,
		`<loc>https://example.com/events/a&amp;b</loc>`,
		`<lastmod>2026-12-06</lastmod>`,
		`hreflang="es" href="https://example.com/"`,
		`hreflang="en" href="https://example.com/en/"`,
		`xmlns:xhtml="http://www.w3.org/1999/xhtml"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("sitemap lacks %s:\n%s", want, body)
		}
	}
	if strings.Count(body, "<lastmod>") != 1 {
		t.Error("lastmod must appear only for a page that has a date")
	}
	dec := xml.NewDecoder(strings.NewReader(body))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Errorf("sitemap is not well-formed XML: %v", err)
			}
			break
		}
	}
}

func TestSitemapSplitsIntoAnIndexPastTheLimit(t *testing.T) {
	var urls []seo.URL
	for i := 0; i < 5; i++ {
		urls = append(urls, seo.URL{Path: fmt.Sprintf("/p/%d", i)})
	}
	h := seo.Sitemap("https://example.com", source(urls...), seo.WithPageSize(2))
	index := serve(h, "/sitemap.xml").Body.String()
	if !strings.Contains(index, "<sitemapindex") || strings.Count(index, "<sitemap>") != 3 ||
		!strings.Contains(index, "<loc>https://example.com/sitemap.xml?page=3</loc>") {
		t.Fatalf("index = %s", index)
	}
	last := serve(h, "/sitemap.xml?page=3").Body.String()
	if strings.Count(last, "<url>") != 1 || !strings.Contains(last, "/p/4") {
		t.Errorf("page 3 = %s", last)
	}
	for _, bad := range []string{"0", "4", "x", "-1"} {
		if got := serve(h, "/sitemap.xml?page="+bad).Code; got != http.StatusNotFound {
			t.Errorf("page=%s status = %d, want 404", bad, got)
		}
	}
}

func TestSitemapSkipsPrivatePathsAndBadURLs(t *testing.T) {
	h := seo.Sitemap("https://example.com", source(
		seo.URL{Path: "/ok"}, seo.URL{Path: "/admin/"}, seo.URL{Path: "/admin/post/"}, seo.URL{Path: "/accounts/login/"},
		seo.URL{Path: "https://evil.example/x"}, seo.URL{Path: "//evil.example/x"}, seo.URL{Path: ""}, seo.URL{Path: "/post#intro"},
	))
	body := serve(h, "/sitemap.xml").Body.String()
	if strings.Count(body, "<url>") != 1 || !strings.Contains(body, "/ok") {
		t.Errorf("sitemap = %s, want only /ok", body)
	}
}

func TestSitemapSourceErrorIs500WithoutDetail(t *testing.T) {
	h := seo.Sitemap("https://example.com", func(context.Context) ([]seo.URL, error) { return nil, errors.New("db password=hunter2") })
	w := serve(h, "/sitemap.xml")
	if w.Code != 500 || strings.Contains(w.Body.String(), "hunter2") {
		t.Errorf("status %d body %q", w.Code, w.Body.String())
	}
}

func TestSitemapPanicsOnABadOrigin(t *testing.T) {
	for _, origin := range []string{"", "example.com", "ftp://example.com", "https://", "https://example.com/path?x"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("origin %q did not panic", origin)
				}
			}()
			seo.Sitemap(origin, source())
		}()
	}
}

func TestRobotsNamesTheSitemapAndDisallowsAdminByDefault(t *testing.T) {
	body := serve(seo.Robots("https://example.com"), "/robots.txt").Body.String()
	for _, want := range []string{"User-agent: *", "Disallow: /admin/", "Disallow: /accounts/", "Sitemap: https://example.com/sitemap.xml"} {
		if !strings.Contains(body, want) {
			t.Errorf("robots lacks %q:\n%s", want, body)
		}
	}
	custom := serve(seo.Robots("https://example.com", seo.Disallow("/cart/"), seo.SitemapPath("/map.xml")), "/robots.txt").Body.String()
	if !strings.Contains(custom, "Disallow: /cart/") || strings.Contains(custom, "/admin/") || !strings.Contains(custom, "/map.xml") {
		t.Errorf("custom robots = %s", custom)
	}
}

func TestJSONLDEscapesScriptBreakers(t *testing.T) {
	out, err := seo.JSONLD(map[string]any{"@type": "Event", "name": `</script><script>alert(1)</script> & <!--`, "x": "\u2028"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Count(s, "</script") != 1 || strings.Contains(s, "<!--") || strings.Contains(s, "\u2028") || strings.Contains(s, "alert(1)</") {
		t.Errorf("unsafe output: %s", s)
	}
	if !strings.HasPrefix(s, `<script type="application/ld+json">`) || !strings.HasSuffix(s, "</script>") {
		t.Errorf("wrapper = %s", s)
	}
}

func TestJSONLDCarriesTheNonceAndRefusesUnencodableValues(t *testing.T) {
	out, err := seo.JSONLD(map[string]any{"a": 1}, seo.WithNonce("abc123"))
	if err != nil || !strings.Contains(string(out), ` nonce="abc123"`) {
		t.Errorf("out = %s, err = %v", out, err)
	}
	if _, err := seo.JSONLD(map[string]any{"c": make(chan int)}); err == nil {
		t.Error("an unencodable value must be an error")
	}
	if _, err := seo.JSONLD(1, seo.WithNonce(`"><script>`)); err == nil {
		t.Error("a nonce with quotes must be refused")
	}
}

// The strict policy governs scripts that run. An application/ld+json block is
// a data block the browser never executes, so the policy neither needs nor
// refuses it; the helper still adds the request's nonce so a stricter
// intermediary that does inspect it accepts the block.
func TestJSONLDUnderTheStrictPolicy(t *testing.T) {
	var body string
	h := tango.SecurityHeaders()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := seo.JSONLD(map[string]any{"@type": "Thing"}, seo.WithNonce(tango.CSPNonce(r.Context())))
		if err != nil {
			t.Error(err)
		}
		body = string(out)
	}))
	w := serve(h, "/")
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'nonce-") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("policy = %s", csp)
	}
	if !strings.Contains(body, `nonce="`) || strings.Contains(body, `nonce=""`) {
		t.Errorf("block lacks the request nonce: %s", body)
	}
	if !strings.Contains(csp, "'nonce-"+between(body, `nonce="`, `"`)+"'") {
		t.Errorf("the block's nonce is not the policy's: %s vs %s", body, csp)
	}
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	return s[:strings.Index(s, b)]
}

// A failing source is logged on the server, with its error, while the client
// sees only a bare 500.
func TestSitemapLogsTheSourceError(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	h := seo.Sitemap("https://example.com", func(context.Context) ([]seo.URL, error) { return nil, errors.New("db down") }, seo.WithLogger(logger))
	if w := serve(h, "/sitemap.xml"); w.Code != 500 || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
	for _, want := range []string{"level=ERROR", "db down", "/sitemap.xml"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log %q lacks %q", logged.String(), want)
		}
	}
}

func TestSitemapAlternateWithAFragmentIsDropped(t *testing.T) {
	h := seo.Sitemap("https://example.com", source(seo.URL{Path: "/post", Alternates: []seo.Alternate{{Lang: "es", Path: "/es/post#intro"}, {Lang: "it", Path: "/it/post"}}}))
	body := serve(h, "/sitemap.xml").Body.String()
	if strings.Contains(body, "#intro") || !strings.Contains(body, "/it/post") {
		t.Errorf("sitemap = %s, want the it alternate only", body)
	}
}

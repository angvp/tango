// Package seo serves what search engines ask a site for: sitemap.xml
// (split into an index past the protocol's 50,000 URLs, with hreflang
// alternates), robots.txt, and JSON-LD blocks that cannot break out of their
// script element.
//
// The package owns no routes and scans none. The host lists its URLs,
// usually from a database query, and mounts the handlers where it wants
// them.
package seo

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MaxURLsPerSitemap is the sitemap protocol's limit for one file.
const MaxURLsPerSitemap = 50000

// Alternate is another language version of a page, for hreflang.
type Alternate struct {
	// Lang is a BCP 47 tag such as "es" or "en-CA", or "x-default".
	Lang string
	Path string
}

// URL is one page. Path is a site-relative path starting with "/"; the
// origin is configuration, never part of the data. LastMod is left zero for a
// page with no real modification date.
type URL struct {
	Path       string
	LastMod    time.Time
	Alternates []Alternate
}

// Source lists the pages. It runs on every request to the sitemap, so cache
// it in the host when the query is expensive.
type Source func(ctx context.Context) ([]URL, error)

// privatePrefixes are never listed: the admin and account pages.
var privatePrefixes = []string{"/admin", "/accounts"}

type sitemapConfig struct {
	pageSize int
	logger   *slog.Logger
}

// SitemapOption configures Sitemap.
type SitemapOption func(*sitemapConfig)

// WithPageSize sets how many URLs one sitemap file holds, 50,000 at most. It
// exists for tests and for hosts that want smaller files.
func WithPageSize(n int) SitemapOption {
	return func(c *sitemapConfig) {
		if n > 0 && n <= MaxURLsPerSitemap {
			c.pageSize = n
		}
	}
}

// WithLogger sets where Sitemap logs a failing Source or render, with the
// error and the request path; the client sees only a bare 500. Nil, or no
// option, uses slog.Default.
func WithLogger(logger *slog.Logger) SitemapOption {
	return func(c *sitemapConfig) { c.logger = logger }
}

// Sitemap serves the sitemap at the path it is mounted on, usually
// /sitemap.xml. With more URLs than one file holds it serves a sitemap index
// there, and each file at the same path with ?page=N. origin is the public
// address, such as "https://example.com"; it panics when origin is not an
// http or https URL with a host and nothing after it. A URL whose Path is
// not a plain path, holds a #fragment, or is under /admin or /accounts, is
// skipped, and so is an alternate whose Path is not a plain path or holds a
// fragment.
func Sitemap(origin string, source Source, opts ...SitemapOption) http.Handler {
	base := mustOrigin(origin)
	cfg := sitemapConfig{pageSize: MaxURLsPerSitemap}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.logger == nil {
		cfg.logger = slog.Default()
	}
	unavailable := func(w http.ResponseWriter, r *http.Request, stage string, err error) {
		cfg.logger.ErrorContext(r.Context(), "seo: sitemap unavailable", "stage", stage, "path", r.URL.Path, "error", err)
		http.Error(w, "sitemap unavailable", http.StatusInternalServerError)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		urls, err := source(r.Context())
		if err != nil {
			unavailable(w, r, "source", err)
			return
		}
		urls = publicURLs(urls)
		pages := (len(urls) + cfg.pageSize - 1) / cfg.pageSize
		raw := r.URL.Query().Get("page")
		var body []byte
		switch {
		case raw == "" && pages <= 1:
			body, err = renderURLSet(base, urls)
		case raw == "":
			body, err = renderIndex(base, r.URL.Path, pages)
		default:
			n, convErr := strconv.Atoi(raw)
			if convErr != nil || n < 1 || n > pages {
				http.NotFound(w, r)
				return
			}
			lo, hi := (n-1)*cfg.pageSize, n*cfg.pageSize
			if hi > len(urls) {
				hi = len(urls)
			}
			body, err = renderURLSet(base, urls[lo:hi])
		}
		if err != nil {
			unavailable(w, r, "render", err)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write(body)
	})
}

func publicURLs(urls []URL) []URL {
	kept := make([]URL, 0, len(urls))
	for _, u := range urls {
		if !sitemapPath(u.Path) || isPrivate(u.Path) {
			continue
		}
		kept = append(kept, u)
	}
	return kept
}

func plainPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.ContainsAny(p, "\\\r\n\t ")
}

// sitemapPath is a plain path without a #fragment: a crawler drops the
// fragment, so the URL listed would not be the one indexed. A query string is
// kept, since a page can be canonical with one.
func sitemapPath(p string) bool {
	return plainPath(p) && !strings.Contains(p, "#")
}

func isPrivate(p string) bool {
	for _, prefix := range privatePrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

func mustOrigin(origin string) string {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		panic(fmt.Sprintf("seo: origin %q must be an http or https address such as https://example.com", origin))
	}
	return u.Scheme + "://" + u.Host
}

type xmlLink struct {
	Rel      string `xml:"rel,attr"`
	Hreflang string `xml:"hreflang,attr"`
	Href     string `xml:"href,attr"`
}

type xmlURL struct {
	Loc     string    `xml:"loc"`
	LastMod string    `xml:"lastmod,omitempty"`
	Links   []xmlLink `xml:"xhtml:link"`
}

type xmlURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	NS      string   `xml:"xmlns,attr"`
	XHTML   string   `xml:"xmlns:xhtml,attr"`
	URLs    []xmlURL `xml:"url"`
}

func renderURLSet(base string, urls []URL) ([]byte, error) {
	set := xmlURLSet{NS: "http://www.sitemaps.org/schemas/sitemap/0.9", XHTML: "http://www.w3.org/1999/xhtml"}
	for _, u := range urls {
		entry := xmlURL{Loc: base + u.Path}
		if !u.LastMod.IsZero() {
			entry.LastMod = u.LastMod.UTC().Format("2006-01-02")
		}
		for _, a := range u.Alternates {
			if a.Lang == "" || !sitemapPath(a.Path) {
				continue
			}
			entry.Links = append(entry.Links, xmlLink{Rel: "alternate", Hreflang: a.Lang, Href: base + a.Path})
		}
		set.URLs = append(set.URLs, entry)
	}
	return marshal(set)
}

type xmlSitemapRef struct {
	Loc string `xml:"loc"`
}

type xmlIndex struct {
	XMLName  xml.Name        `xml:"sitemapindex"`
	NS       string          `xml:"xmlns,attr"`
	Sitemaps []xmlSitemapRef `xml:"sitemap"`
}

func renderIndex(base, path string, pages int) ([]byte, error) {
	index := xmlIndex{NS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	for i := 1; i <= pages; i++ {
		index.Sitemaps = append(index.Sitemaps, xmlSitemapRef{Loc: base + path + "?page=" + strconv.Itoa(i)})
	}
	return marshal(index)
}

func marshal(v any) ([]byte, error) {
	out, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

type robotsConfig struct {
	disallow    []string
	sitemapPath string
}

// RobotsOption configures Robots.
type RobotsOption func(*robotsConfig)

// Disallow replaces the default disallowed paths (/admin/ and /accounts/)
// with these. Call it once with every path.
func Disallow(paths ...string) RobotsOption {
	return func(c *robotsConfig) { c.disallow = append([]string(nil), paths...) }
}

// SitemapPath names the sitemap in robots.txt. The default is /sitemap.xml.
func SitemapPath(path string) RobotsOption { return func(c *robotsConfig) { c.sitemapPath = path } }

// Robots serves a robots.txt that allows every crawler, disallows the
// private paths and names the sitemap. It panics on a bad origin or a path
// that is not a plain path.
func Robots(origin string, opts ...RobotsOption) http.Handler {
	base := mustOrigin(origin)
	cfg := robotsConfig{disallow: []string{"/admin/", "/accounts/"}, sitemapPath: "/sitemap.xml"}
	for _, opt := range opts {
		opt(&cfg)
	}
	for _, p := range append([]string{cfg.sitemapPath}, cfg.disallow...) {
		if !plainPath(p) {
			panic(fmt.Sprintf("seo: robots path %q must start with a single /", p))
		}
	}
	sort.Strings(cfg.disallow)
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	for _, p := range cfg.disallow {
		b.WriteString("Disallow: " + p + "\n")
	}
	if len(cfg.disallow) == 0 {
		b.WriteString("Disallow:\n")
	}
	b.WriteString("\nSitemap: " + base + cfg.sitemapPath + "\n")
	body := b.String()
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(body))
	})
}

type jsonLDConfig struct{ nonce string }

// JSONLDOption configures JSONLD.
type JSONLDOption func(*jsonLDConfig)

// WithNonce adds the request's CSP nonce (tango.CSPNonce) to the script
// element.
func WithNonce(nonce string) JSONLDOption { return func(c *jsonLDConfig) { c.nonce = nonce } }

// JSONLD returns a <script type="application/ld+json"> element holding
// value, encoded so that no string in it can end the element or open a
// comment: <, > and & are written as \u escapes, as are U+2028 and U+2029.
// The result is HTML the caller can place in a template as is; it is built
// here so the caller never has to mark JSON as template.JS.
func JSONLD(value any, opts ...JSONLDOption) (template.HTML, error) {
	var cfg jsonLDConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if strings.ContainsAny(cfg.nonce, "\"'<>& \r\n\t") {
		return "", errors.New("seo: nonce contains a character that is not valid in an attribute")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf) // escapes <, > and & by default
	if err := enc.Encode(value); err != nil {
		return "", fmt.Errorf("seo: encoding JSON-LD: %w", err)
	}
	body := strings.TrimSpace(buf.String())
	body = strings.NewReplacer(" ", ` `, " ", ` `).Replace(body)
	attr := ""
	if cfg.nonce != "" {
		attr = ` nonce="` + cfg.nonce + `"`
	}
	// #nosec G203 -- body is JSON with every HTML-significant byte escaped.
	return template.HTML(`<script type="application/ld+json"` + attr + `>` + body + `</script>`), nil
}

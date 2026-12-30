# Sitemap, robots.txt and structured data

`github.com/angvp/tango/seo` serves the files search engines ask for. It owns no routes: you list your pages and mount the handlers.

```go
import "github.com/angvp/tango/seo"

const origin = "https://example.com" // from configuration

sitemap := seo.Sitemap(origin, func(ctx context.Context) ([]seo.URL, error) {
	events, err := listPublishedEvents(ctx)
	if err != nil {
		return nil, err
	}
	urls := []seo.URL{{Path: "/", Alternates: []seo.Alternate{{Lang: "es", Path: "/"}, {Lang: "en", Path: "/en/"}}}}
	for _, e := range events {
		urls = append(urls, seo.URL{
			Path:    "/eventos/" + e.Slug,
			LastMod: e.UpdatedAt,
			Alternates: []seo.Alternate{
				{Lang: "es", Path: "/eventos/" + e.Slug},
				{Lang: "en", Path: "/en/events/" + e.Slug},
			},
		})
	}
	return urls, nil
})
robots := seo.Robots(origin)
```

Register both as plain routes (`GET /sitemap.xml`, `GET /robots.txt`).

## Sitemap

- URLs come from your function, so database rows and content files work the same way. It runs on every request: cache the result in your code if the query is heavy.
- `Path` is a site-relative path. The origin is configuration, not request data, and `Sitemap` panics at start-up if it is not an `http` or `https` address.
- `LastMod` is written (as a UTC date) only when set. Leave it zero rather than invent a date.
- `Alternates` write `xhtml:link rel="alternate" hreflang` entries. List every language version of a page on each of them, including itself, and add `x-default` if you have one.
- More than 50,000 URLs (the protocol's limit) turns `/sitemap.xml` into a sitemap index whose entries are `/sitemap.xml?page=N`. Nothing to configure; `seo.WithPageSize(n)` makes the files smaller.
- Paths under `/admin` and `/accounts`, anything that is not a plain `/path`, and a path with a `#fragment` (crawlers drop it) are skipped. A query string is kept.
- A failing `source` answers `500` with no detail. The error is logged at error level with the request path, to `slog.Default` or the logger given with `seo.WithLogger(logger)`.

## robots.txt

`Robots(origin)` allows every crawler, disallows `/admin/` and `/accounts/`, and names the sitemap. `seo.Disallow(...)` replaces the disallowed paths and `seo.SitemapPath(...)` renames the sitemap. If you moved the admin with [`admin.WithPath`](admin-registration.md#serving-the-admin-at-another-path), do not list its path here: anyone can read the file, and the admin already answers with `X-Robots-Tag: noindex`.

`robots.txt` is advice to crawlers, not access control: a page that must stay private needs authentication.

## JSON-LD

```go
block, err := seo.JSONLD(map[string]any{
	"@context": "https://schema.org",
	"@type":    "Event",
	"name":     event.Name,
}, seo.WithNonce(tango.CSPNonce(ctx.Context())))
```

Put `block` (a `template.HTML`) in the template. Every string in it is escaped so that none can end the `<script>` or open an HTML comment, which is the reason to use the helper rather than marking JSON as `template.JS`.

Under `tango.SecurityHeaders`' strict policy, an `application/ld+json` block is data: browsers do not run it, and Content-Security-Policy governs scripts that run, so the policy neither blocks the block nor needs `'unsafe-inline'`. `WithNonce` still stamps the request's nonce on the element, which the tests check against the header, so a tool that inspects every `<script>` accepts it. This is what the CSP specification says and what the tests assert about the header and the markup; it has not been run in a browser.

## Not included

Page metadata (title, description, canonical, Open Graph, Twitter cards) is template work: a `<head>` partial fed by a struct in your handler is all it takes, and the `tango-web` site shows one (`site/meta.go`). The package does not generate `image` or `video` sitemap extensions, news sitemaps, or per-bot rules in `robots.txt`.

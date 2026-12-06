# Agent Recipe: Sitemap, robots.txt and JSON-LD

Use this when a public site needs `sitemap.xml`, `robots.txt`, hreflang alternates or structured data.

Canonical files: `seo/seo.go`, `seo/seo_test.go`. Human guide: `docs/guides/seo.md`.

## Rule

- `seo.Sitemap(origin, source)` and `seo.Robots(origin)` return `http.Handler`s. Mount them yourself; the package owns no routes and scans no filesystem or route table. `origin` is configuration (`https://example.com`), never taken from the request.
- `source` returns `[]seo.URL` with site-relative paths, a `LastMod` only when the page has a real date, and `Alternates` for each language version (include the page itself).
- Past 50,000 URLs the same path serves an index and `?page=N` serves the files. `/admin` and `/accounts` paths are skipped.
- Put JSON-LD in a page with `seo.JSONLD(value, seo.WithNonce(tango.CSPNonce(ctx.Context())))`. Never mark JSON as `template.JS` or build the script tag by hand.
- Page metadata (title, description, canonical, Open Graph) is template work, not part of the package.

## Don't

- Don't list pages that are noindex, behind login or duplicates of another URL.
- Don't build the origin from `r.Host`.

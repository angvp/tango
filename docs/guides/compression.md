# Compression

`tango.Compress()` encodes a route's responses for clients that accept an encoding. It is off until a route asks for it.

## When a proxy already compresses, use the proxy

If a reverse proxy or CDN sits in front of the application (nginx, Caddy, a load balancer, a CDN), let it compress: it does so once for every route, close to the client, and the application spends no CPU on it. Use `tango.Compress()` when nothing in front compresses, or for routes the proxy does not handle.

## Turning it on

`Compress` is a route option, not a middleware, so it cannot be placed in `Config.Middleware` and a project chooses the routes it compresses:

```go
tango.Path(http.MethodGet, "/books/", listBooks, tango.Name("list"), tango.Compress())
tango.JSONPath(http.MethodGet, "/api/books/", apiBooks, tango.Compress())
```

It wraps the route just inside the global middleware, whatever the order of the route's options.

## What gets encoded

A response is encoded when all of these hold:

- The request's `Accept-Encoding` accepts an encoding the route offers, by quality: `gzip;q=0` refuses gzip and `*` accepts it. When the client accepts nothing on offer, the answer is unencoded, never `406`.
- The request is not `HEAD` and has no `Range` header.
- The status is from `200` to `299`, but not `204` or `206`. A `304` is never encoded.
- The response has no `Content-Encoding` yet.
- Its `Content-Type` is `text/*` (except `text/event-stream`), `application/json`, `application/javascript`, `application/xml` or `image/svg+xml`. Without a `Content-Type`, the type is sniffed from the unencoded body first, as `net/http` would.
- The body reaches 1 KiB before the handler's first `Flush`. A smaller body, or a stream flushed before 1 KiB, goes out unencoded so it arrives as it is flushed.

When it encodes, `Compress` sets `Content-Encoding`, drops `Content-Length` and makes a strong `ETag` weak (`"abc"` becomes `W/"abc"`), so a cache does not treat the encoded and unencoded bytes as the same representation. `If-None-Match` compares weakly, so revalidation still answers `304`. Every response from the route, encoded or not, carries `Vary: Accept-Encoding`.

Downloads through [`storage.Serve`](uploads.md) work under `Compress`: a whole text file is encoded, and a `Range` request gets the exact bytes unencoded. Event streams are never encoded, so each event arrives when it is flushed. `http.ResponseController` reaches the underlying writer, for flushing, deadlines and hijacking.

## Options

- `tango.CompressLevel(n)` sets gzip's level, from 1 (fastest) to 9 (smallest). The default is 6. Any other value panics when the route is declared.
- `tango.Encoders(...)` adds encodings from an adapter module, preferred over gzip when the client accepts both equally. brotli lives in its own module, `github.com/angvp/tango/compress/brotli`, so projects that do not use it do not download it. Its level is 4 by default; `brotli.Encoder(brotli.Level(n))` takes 0 to 11:

```go
import "github.com/angvp/tango/compress/brotli"

tango.Compress(tango.Encoders(brotli.Encoder()))
```

An encoding of your own implements `tango.Encoder`: its `Accept-Encoding` token and a constructor for a writer with `Write`, `Flush`, `Close` and `Reset`. `Compress` pools the writers.

## Not included

Serving precompressed `.gz` or `.br` files, compression of request bodies, and a project-wide switch.

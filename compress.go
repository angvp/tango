package tango

import (
	"compress/gzip"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// compressMinSize is the smallest body worth encoding.
const compressMinSize = 1024

// Encoder is one content coding Compress can answer with, such as gzip.
// The core ships gzip; an adapter module adds others, such as brotli.
type Encoder interface {
	// Encoding is the Accept-Encoding token, such as "gzip" or "br".
	Encoding() string
	// NewWriter returns a writer encoding into w, configured as the
	// encoder was built.
	NewWriter(w io.Writer) EncodeWriter
}

// EncodeWriter encodes what it is written. Compress pools them: Reset
// points one at a new destination.
type EncodeWriter interface {
	io.WriteCloser
	Flush() error
	Reset(w io.Writer)
}

// CompressOption configures Compress.
type CompressOption func(*compressConfig)

type compressConfig struct {
	gzipLevel int
	extra     []Encoder
}

// CompressLevel sets gzip's level, 1 (fastest) to 9 (smallest); the default
// is 6. It panics outside that range.
func CompressLevel(level int) CompressOption {
	if level < gzip.BestSpeed || level > gzip.BestCompression {
		panic(fmt.Sprintf("tango: CompressLevel(%d): gzip levels are 1 to 9", level))
	}
	return func(c *compressConfig) { c.gzipLevel = level }
}

// Encoders adds encodings, preferred over gzip in the order given when the
// client accepts them equally.
func Encoders(encoders ...Encoder) CompressOption {
	return func(c *compressConfig) { c.extra = append(c.extra, encoders...) }
}

// Compress encodes the route's responses when the client accepts an
// encoding: gzip, plus any added with Encoders. It is a route option, so a
// project chooses the routes it compresses; it sits just inside the global
// middleware, whatever the order of the options.
//
// A response is encoded only when its Content-Type is text/* (except
// text/event-stream), application/json, application/javascript,
// application/xml or image/svg+xml, and its body reaches 1 KiB before the
// first Flush. HEAD requests, requests with a Range header, responses that
// already carry Content-Encoding, and statuses other than 200 to 299
// (except 206 and 204) pass through. Every response gets Vary:
// Accept-Encoding. Encoding drops Content-Length and makes a strong ETag
// weak. Nothing acceptable means an unencoded answer, never 406.
func Compress(opts ...CompressOption) RouteOption {
	config := compressConfig{gzipLevel: gzip.DefaultCompression}
	for _, opt := range opts {
		opt(&config)
	}
	encoders := append(append([]Encoder(nil), config.extra...), gzipEncoder{level: config.gzipLevel})
	c := &compression{encoders: make([]pooledEncoder, len(encoders))}
	for i, encoder := range encoders {
		c.encoders[i] = newPooledEncoder(encoder)
	}
	return func(route *Route) { route.compress = c }
}

type gzipEncoder struct{ level int }

func (gzipEncoder) Encoding() string { return "gzip" }

func (e gzipEncoder) NewWriter(w io.Writer) EncodeWriter {
	writer, err := gzip.NewWriterLevel(w, e.level)
	if err != nil {
		panic(err) // CompressLevel validated the level
	}
	return writer
}

type pooledEncoder struct {
	encoding string
	pool     *sync.Pool
}

func newPooledEncoder(encoder Encoder) pooledEncoder {
	return pooledEncoder{
		encoding: strings.ToLower(encoder.Encoding()),
		pool:     &sync.Pool{New: func() any { return encoder.NewWriter(io.Discard) }},
	}
}

// compression is one Compress call's encoders and their pools.
type compression struct {
	encoders []pooledEncoder
}

func (c *compression) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoder, ok := c.choose(r)
		if !ok || r.Method == http.MethodHead || r.Header.Get("Range") != "" {
			vw := &varyWriter{ResponseWriter: w}
			next.ServeHTTP(vw, r)
			vw.finish()
			return
		}
		cw := &compressWriter{ResponseWriter: w, encoder: encoder}
		defer cw.release()
		next.ServeHTTP(cw, r)
		cw.finish()
	})
}

// choose picks the encoding the request accepts with the highest quality,
// earlier encoders winning ties.
func (c *compression) choose(r *http.Request) (pooledEncoder, bool) {
	qualities := parseAcceptEncoding(r.Header.Values("Accept-Encoding"))
	best, bestQ := pooledEncoder{}, 0.0
	for _, encoder := range c.encoders {
		q, ok := qualities[encoder.encoding]
		if !ok {
			q = qualities["*"]
		}
		if q > bestQ {
			best, bestQ = encoder, q
		}
	}
	return best, bestQ > 0
}

func parseAcceptEncoding(values []string) map[string]float64 {
	qualities := map[string]float64{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			token = strings.ToLower(strings.TrimSpace(token))
			if token == "" {
				continue
			}
			q := 1.0
			if name, raw, ok := strings.Cut(strings.TrimSpace(params), "="); ok && strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
					q = parsed
				}
			}
			qualities[token] = q
		}
	}
	return qualities
}

// addVary adds Accept-Encoding to h's Vary once.
func addVary(h http.Header) {
	for _, value := range h.Values("Vary") {
		for _, part := range strings.Split(value, ",") {
			if token := strings.TrimSpace(part); token == "*" || strings.EqualFold(token, "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

// varyWriter passes a response through, adding Vary when headers go out.
type varyWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *varyWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		addVary(w.Header())
		w.wroteHeader = status >= 200
	}
	w.ResponseWriter.WriteHeader(status)
}

// finish adds Vary to a response the handler never started: net/http
// sends its implicit 200 with the headers as they stand.
func (w *varyWriter) finish() {
	if !w.wroteHeader {
		addVary(w.Header())
	}
}

func (w *varyWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *varyWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *varyWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type compressMode int

const (
	modeUndecided compressMode = iota // headers held, body buffered
	modePassthrough
	modeEncoding
)

// compressWriter holds the status and the first bytes until it knows
// whether to encode.
type compressWriter struct {
	http.ResponseWriter
	encoder pooledEncoder
	writer  EncodeWriter
	mode    compressMode
	status  int
	buffer  []byte
}

func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressWriter) WriteHeader(status int) {
	if w.status != 0 || w.mode != modeUndecided {
		return
	}
	if status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.status = status
	if !w.encodable() {
		w.passthrough()
	}
}

func (w *compressWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	switch w.mode {
	case modePassthrough:
		return w.ResponseWriter.Write(p)
	case modeEncoding:
		return w.writer.Write(p)
	}
	w.buffer = append(w.buffer, p...)
	if len(w.buffer) >= compressMinSize {
		if err := w.decide(true); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush sends what is held: a body still under the minimum goes out
// unencoded, so a stream arrives as it is flushed.
func (w *compressWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.mode == modeUndecided {
		_ = w.decide(false)
	}
	if w.mode == modeEncoding {
		_ = w.writer.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// finish completes the response after the handler returns normally. A
// handler that wrote nothing, such as one that hijacked the connection,
// gets nothing written.
func (w *compressWriter) finish() {
	switch w.mode {
	case modeUndecided:
		if w.status == 0 {
			addVary(w.Header()) // nothing written: net/http sends the implicit 200
			return
		}
		_ = w.decide(false)
	case modeEncoding:
		_ = w.writer.Close()
		w.release()
	}
}

func (w *compressWriter) release() {
	if w.writer != nil {
		w.writer.Reset(io.Discard)
		w.encoder.pool.Put(w.writer)
		w.writer = nil
	}
}

// encodable reports whether the held headers allow encoding.
func (w *compressWriter) encodable() bool {
	if w.status < 200 || w.status > 299 || w.status == http.StatusNoContent || w.status == http.StatusPartialContent {
		return false
	}
	h := w.Header()
	if h.Get("Content-Encoding") != "" {
		return false
	}
	contentType := h.Get("Content-Type")
	return contentType == "" || compressibleType(contentType)
}

// decide ends the undecided state: encoding when encode is set and the
// sniffed or declared type allows it, passthrough otherwise.
func (w *compressWriter) decide(encode bool) error {
	h := w.Header()
	if h.Get("Content-Type") == "" && len(w.buffer) > 0 {
		h.Set("Content-Type", http.DetectContentType(w.buffer))
	}
	if !encode || !compressibleType(h.Get("Content-Type")) {
		w.passthrough()
		return w.drain(w.ResponseWriter)
	}
	w.mode = modeEncoding
	h.Set("Content-Encoding", w.encoder.encoding)
	h.Del("Content-Length")
	if etag := h.Get("ETag"); strings.HasPrefix(etag, `"`) {
		h.Set("ETag", "W/"+etag)
	}
	addVary(h)
	w.ResponseWriter.WriteHeader(w.status)
	w.writer = w.encoder.pool.Get().(EncodeWriter)
	w.writer.Reset(w.ResponseWriter)
	return w.drain(w.writer)
}

func (w *compressWriter) passthrough() {
	w.mode = modePassthrough
	addVary(w.Header())
	w.ResponseWriter.WriteHeader(w.status)
}

func (w *compressWriter) drain(dst io.Writer) error {
	if len(w.buffer) == 0 {
		return nil
	}
	_, err := dst.Write(w.buffer)
	w.buffer = nil
	return err
}

// compressibleType reports whether contentType is on the allow-list.
func compressibleType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch mediaType {
	case "text/event-stream":
		return false
	case "application/json", "application/javascript", "application/xml", "image/svg+xml":
		return true
	}
	return strings.HasPrefix(mediaType, "text/")
}

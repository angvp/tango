package tango

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// ErrorPages turns on HTML error pages. With it set in Config, an error
// response answers an HTML page when the request's Accept header takes
// text/html and does not prefer application/json, and the Error body
// otherwise.
//
// Templates, when set, holds the host's pages: "<status>.html" (such as
// "404.html") is tried first, then "4xx.html" or "5xx.html". A status with
// neither gets a minimal built-in page. Every template is parsed when the
// registry is built, so a broken one fails start-up. A page receives an
// ErrorPageData, never the error's cause.
type ErrorPages struct {
	Templates fs.FS
	// TemplateSet, when set, is searched together with Templates, allowing
	// error pages to share site layouts. The most specific name wins whichever
	// source holds it: "<status>.html" from either, then "4xx.html" or
	// "5xx.html" from either, TemplateSet first at each name.
	TemplateSet *template.Template
	// Data, when set, supplies the template data passed to a host error page.
	// The built-in fallback page always receives ErrorPageData.
	Data func(*http.Request, ErrorPageData) any
}

// ErrorPageData is what an error page template receives.
type ErrorPageData struct {
	Status     int
	StatusText string
	Message    string
	Code       string
	Fields     map[string]string
	// Nonce is the response's CSP nonce, or "" without one: for a host
	// page with an inline style or script.
	Nonce string
}

// errorPages holds the parsed pages; nil means JSON only.
type errorPages struct {
	byName      map[string]*template.Template
	templateSet *template.Template
	data        func(*http.Request, ErrorPageData) any
}

var builtInErrorPage = template.Must(template.New("error").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Status}} {{.StatusText}}</title>
</head>
<body>
<main>
<h1>{{.Status}} {{.StatusText}}</h1>
{{if ne .Message .StatusText}}<p>{{.Message}}</p>{{end}}
{{if .Fields}}<ul>{{range $field, $problem := .Fields}}<li>{{$field}}: {{$problem}}</li>{{end}}</ul>{{end}}
</main>
</body>
</html>
`))

func newErrorPages(config *ErrorPages) (*errorPages, error) {
	if config == nil {
		return nil, nil
	}
	pages := &errorPages{
		byName:      map[string]*template.Template{},
		templateSet: config.TemplateSet,
		data:        config.Data,
	}
	if config.Templates == nil {
		return pages, nil
	}
	names, err := fs.Glob(config.Templates, "*.html")
	if err != nil {
		return nil, fmt.Errorf("tango: ErrorPages: %w", err)
	}
	for _, name := range names {
		if !isErrorPageName(strings.TrimSuffix(name, ".html")) {
			continue
		}
		parsed, err := template.ParseFS(config.Templates, name)
		if err != nil {
			return nil, fmt.Errorf("tango: ErrorPages: %s: %w", name, err)
		}
		pages.byName[name] = parsed
	}
	return pages, nil
}

func isErrorPageName(base string) bool {
	if base == "4xx" || base == "5xx" {
		return true
	}
	status, err := strconv.Atoi(base)
	return err == nil && status >= 400 && status <= 599
}

func (p *errorPages) hostTemplate(status int) *template.Template {
	for _, name := range []string{strconv.Itoa(status) + ".html", strconv.Itoa(status/100) + "xx.html"} {
		if p.templateSet != nil {
			if page := p.templateSet.Lookup(name); page != nil {
				return page
			}
		}
		if page, ok := p.byName[name]; ok {
			return page
		}
	}
	return nil
}

// writeError answers an error response: an HTML page when pages are on and
// the request wants HTML, the Error body otherwise.
func writeError(w http.ResponseWriter, r *http.Request, pages *errorPages, status int, body errorBody) {
	if pages != nil && wantsHTML(r) && pages.render(w, r, status, body) {
		return
	}
	writeErrorBody(w, status, body)
}

// render writes the page, buffered so a failing host template falls back to
// the built-in page instead of a half-written response.
func (p *errorPages) render(w http.ResponseWriter, r *http.Request, status int, body errorBody) bool {
	data := ErrorPageData{
		Status:     status,
		StatusText: http.StatusText(status),
		Message:    body.Error,
		Code:       body.Code,
		Fields:     body.Fields,
		Nonce:      CSPNonce(r.Context()),
	}
	var page bytes.Buffer
	tmpl := p.hostTemplate(status)
	if tmpl != nil {
		tplData := any(data)
		if p.data != nil {
			if custom := p.data(r, data); custom != nil {
				tplData = custom
			}
		}
		if err := tmpl.Execute(&page, tplData); err != nil {
			page.Reset()
			tmpl = nil
		}
	}
	if tmpl == nil {
		if builtInErrorPage.Execute(&page, data) != nil {
			return false
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(page.Bytes())
	return true
}

// wantsHTML reports whether r's Accept header takes text/html with a quality
// at least that of application/json.
func wantsHTML(r *http.Request) bool {
	html, json := acceptQuality(r.Header.Values("Accept"))
	return html > 0 && html >= json
}

// acceptQuality returns the quality Accept gives text/html and
// application/json; an explicit type beats a wildcard.
func acceptQuality(values []string) (html, json float64) {
	html, json = -1, -1
	wildcard := float64(0)
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			q := 1.0
			if raw, ok := params["q"]; ok {
				if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
					q = parsed
				}
			}
			switch mediaType {
			case "text/html":
				html = q
			case "application/json":
				json = q
			case "*/*":
				wildcard = q
			}
		}
	}
	if json < 0 {
		json = wildcard
	}
	if html < 0 {
		html = 0
	}
	return html, json
}

type errorPagesKey struct{}

// withErrorPages makes pages reachable from the request, for WriteError.
func withErrorPages(next http.Handler, pages *errorPages) http.Handler {
	if pages == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), errorPagesKey{}, pages)))
	})
}

// WriteError answers err as tanGO answers a View's status error, an HTML
// page or the Error body by the request's Accept header, and reports true,
// when Config.ErrorPages is set. Without it, it writes nothing and reports
// false, so middleware keeps its own response. Headers already set on w,
// such as Retry-After, are kept.
func WriteError(w http.ResponseWriter, r *http.Request, err *Error) bool {
	pages, _ := r.Context().Value(errorPagesKey{}).(*errorPages)
	if pages == nil || err == nil {
		return false
	}
	writeError(w, r, pages, err.status(), errorBody{Error: err.message(), Code: err.Code, Fields: err.Fields})
	return true
}

// unmatchedPage answers an Unmatched request no host View handles.
func unmatchedPage(pages *errorPages, status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, pages, status, errorBody{Error: http.StatusText(status), Code: code})
	}
}

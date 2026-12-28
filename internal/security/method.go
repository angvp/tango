package security

import "net/http"

// SafeMethod reports whether method only reads (GET, HEAD, OPTIONS, TRACE),
// so a request with it needs no CSRF or origin check. Every other method,
// unknown ones included, is unsafe.
func SafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}

package security

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// NormalizeOrigins validates a list of trusted origins, each exactly
// scheme://host or scheme://host:port with an http or https scheme and no
// userinfo, path, query or fragment, and returns them lower-cased. A
// malformed entry is an error: dropping it silently would leave a host
// believing an origin was trusted.
func NormalizeOrigins(origins []string) ([]string, error) {
	out := make([]string, 0, len(origins))
	for _, raw := range origins {
		u, err := url.Parse(raw)
		valid := err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
			u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" &&
			!strings.HasSuffix(raw, "/")
		if !valid {
			return nil, fmt.Errorf("%q is not an origin: want scheme://host or scheme://host:port, such as https://app.example.com", raw)
		}
		out = append(out, strings.ToLower(u.Scheme)+"://"+strings.ToLower(u.Host))
	}
	return out, nil
}

// OriginAllowed reports whether an unsafe request may proceed as far as its
// browser-supplied provenance goes. trusted is a list from NormalizeOrigins.
//
//  1. Sec-Fetch-Site: same-origin passes, even when Origin is "null".
//  2. An Origin equal to the request's own scheme and host, or one of
//     trusted, passes whatever Sec-Fetch-Site says: a listed origin on
//     another site or subdomain is the point of listing it.
//  3. Sec-Fetch-Site: cross-site or same-site is refused, and so is any
//     other Origin, "null" included.
//  4. A request with neither header, or one a user started (Sec-Fetch-Site:
//     none), passes: curl and other non-browser clients send neither, and
//     the CSRF token is still required.
//
// Behind a proxy that terminates TLS the request's own scheme is http unless
// a trusted proxy says otherwise (IsHTTPS), so a browser without Fetch
// Metadata would be refused: list the public origin in trusted.
func OriginAllowed(r *http.Request, trusted []string) bool {
	site := strings.ToLower(r.Header.Get("Sec-Fetch-Site"))
	if site == "same-origin" {
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		return strings.EqualFold(origin, requestOrigin(r)) || containsFold(trusted, origin)
	}
	return site != "cross-site" && site != "same-site"
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if IsHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func containsFold(list []string, value string) bool {
	for _, item := range list {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

package tango

import (
	"net"
	"net/http"
	"strings"
)

// ClientIPFromHeader returns middleware that takes the client's address from
// the header name, such as "X-Real-IP", and puts it in the request's
// RemoteAddr. Everything that counts or records by address then sees the
// visitor and not the proxy: the login and registration limits of admin and
// accounts, and ratelimit.RemoteIPKey. Install it in Config.Middleware, before
// any middleware that reads the address.
//
// It is for a hosting platform that sets such a header and does not publish
// its proxies' networks. When you know the networks, use the WithTrustedProxies
// options and RemoteIPKey's instead, which check who is sending the header.
//
// This middleware cannot check that. Name only a header the platform
// overwrites on every request, and make sure nobody reaches the application
// another way: a client that connects directly, over a private network or a
// TCP proxy, can write the header and choose the address it is counted by.
//
// A header that is missing, repeated or not a bare IP address leaves the
// connection's address. It panics when name is empty.
func ClientIPFromHeader(name string) Middleware {
	if strings.TrimSpace(name) == "" {
		panic("tango: ClientIPFromHeader needs a header name")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if values := r.Header.Values(name); len(values) == 1 {
				if ip := net.ParseIP(strings.TrimSpace(values[0])); ip != nil {
					_, port, err := net.SplitHostPort(r.RemoteAddr)
					if err != nil {
						port = "0"
					}
					r = r.WithContext(r.Context()) // a copy: the server's request keeps its address
					r.RemoteAddr = net.JoinHostPort(ip.String(), port)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Package clientip names the client behind an HTTP request, for the
// limiters that count per client. It is the one place that decides whether a
// forwarded header may be believed.
package clientip

import (
	"net"
	"net/http"
	"strings"
)

// Resolve returns the key for r's client.
//
// With no trusted networks it is the connection's remote host, port stripped,
// and no header is read.
//
// With trusted networks, and only for a request whose connection comes from
// inside one of them, the client is read from X-Forwarded-For. The list is
// walked from the right, skipping addresses that are themselves trusted, and
// the first other address is the client: the address the nearest trusted
// proxy actually saw. Whatever the client wrote further left is never used,
// so it cannot pick its own key even when the proxy appends to the header
// rather than replacing it. An entry that is not a bare IP address ends the
// walk, and a request with no usable list is keyed by the connection
// address. No other header is read.
//
// An IPv4 address is its own key, in canonical form. An IPv6 address is keyed
// by its /64 network, such as "2001:db8::/64": a customer usually has a whole
// one, and could otherwise change address for every attempt.
func Resolve(r *http.Request, trusted []*net.IPNet) string {
	peer := remoteHost(r.RemoteAddr)
	if !within(net.ParseIP(peer), trusted) {
		return key(peer)
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := net.ParseIP(strings.TrimSpace(hops[i]))
		if hop == nil {
			return key(peer)
		}
		if !within(hop, trusted) {
			return key(hop.String())
		}
	}
	return key(peer)
}

// key names host's client: see Resolve. A host that is not an IP address is
// its own key.
func key(host string) string {
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if ip.To4() == nil {
		network := net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}
		return network.String()
	}
	return ip.String()
}

func remoteHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// within reports whether ip is inside any network. A nil ip or nil network
// is never a match.
func within(ip net.IP, networks []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range networks {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

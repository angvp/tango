package tango_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/angvp/tango"
)

func TestClientIPFromHeader(t *testing.T) {
	for _, tt := range []struct {
		name   string
		peer   string
		header http.Header
		want   string
	}{
		{"the platform's header", "100.64.0.3:4000", http.Header{"X-Real-Ip": {"203.0.113.7"}}, "203.0.113.7:4000"},
		{"IPv6", "100.64.0.3:4000", http.Header{"X-Real-Ip": {" 2001:DB8::1 "}}, "[2001:db8::1]:4000"},
		{"a peer without a port", "@", http.Header{"X-Real-Ip": {"203.0.113.7"}}, "203.0.113.7:0"},
		{"no header", "100.64.0.3:4000", http.Header{}, "100.64.0.3:4000"},
		{"another header", "100.64.0.3:4000", http.Header{"X-Forwarded-For": {"203.0.113.7"}}, "100.64.0.3:4000"},
		{"repeated", "100.64.0.3:4000", http.Header{"X-Real-Ip": {"6.6.6.6", "203.0.113.7"}}, "100.64.0.3:4000"},
		{"a list", "100.64.0.3:4000", http.Header{"X-Real-Ip": {"6.6.6.6, 203.0.113.7"}}, "100.64.0.3:4000"},
		{"not an address", "100.64.0.3:4000", http.Header{"X-Real-Ip": {"unknown"}}, "100.64.0.3:4000"},
		{"empty", "100.64.0.3:4000", http.Header{"X-Real-Ip": {""}}, "100.64.0.3:4000"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			handler := tango.ClientIPFromHeader("x-real-ip")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.RemoteAddr }))
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr, request.Header = tt.peer, tt.header
			handler.ServeHTTP(httptest.NewRecorder(), request)
			if got != tt.want {
				t.Errorf("RemoteAddr = %q, want %q", got, tt.want)
			}
			if request.RemoteAddr != tt.peer {
				t.Errorf("the caller's request changed to %q", request.RemoteAddr)
			}
		})
	}
}

func TestClientIPFromHeaderNeedsAName(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()
	tango.ClientIPFromHeader(" ")
}

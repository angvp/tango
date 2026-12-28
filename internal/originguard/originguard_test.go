package originguard_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango/internal/originguard"
)

func TestTheGuardRefusesOnlyUnsafeRequestsFromElsewhere(t *testing.T) {
	guard, err := originguard.New([]string{"https://partner.example.net"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		method, origin string
		allowed        bool
	}{
		{http.MethodPost, "http://app.example.com", true},
		{http.MethodPost, "https://partner.example.net", true},
		{http.MethodPost, "https://evil.example.org", false},
		{http.MethodPut, "https://evil.example.org", false},
		{http.MethodPatch, "https://evil.example.org", false},
		{http.MethodDelete, "https://evil.example.org", false},
		{http.MethodGet, "https://evil.example.org", true},
		{http.MethodHead, "https://evil.example.org", true},
		{http.MethodOptions, "https://evil.example.org", true},
		{http.MethodTrace, "https://evil.example.org", true},
		{http.MethodConnect, "https://evil.example.org", false},
		{"get", "https://evil.example.org", false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" from "+tt.origin, func(t *testing.T) {
			reached := false
			handler := guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
			r := httptest.NewRequest(tt.method, "http://app.example.com/save", nil)
			r.Header.Set("Origin", tt.origin)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if reached != tt.allowed {
				t.Fatalf("reached the handler = %v, want %v", reached, tt.allowed)
			}
			if !tt.allowed && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), originguard.Message)) {
				t.Fatalf("answer = %d %q, want a 403 that says why", w.Code, w.Body)
			}
		})
	}
}

func TestAMalformedTrustedOriginIsAnError(t *testing.T) {
	if guard, err := originguard.New([]string{"app.example.com"}); err == nil || guard != nil {
		t.Fatalf("New = %v, %v; want an error", guard != nil, err)
	}
}

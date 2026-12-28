package security_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/angvp/tango/internal/security"
)

func TestNormalizeOriginsLowersValidOnes(t *testing.T) {
	got, err := security.NormalizeOrigins([]string{"https://App.Example.com", "HTTP://localhost:8080"})
	if err != nil || !slices.Equal(got, []string{"https://app.example.com", "http://localhost:8080"}) {
		t.Fatalf("NormalizeOrigins = %q, %v", got, err)
	}
}

func TestNormalizeOriginsRefusesWhatIsNotAnOrigin(t *testing.T) {
	for _, raw := range []string{
		"", "null", "*", "app.example.com", "ftp://app.example.com", "https://",
		"https://app.example.com/", "https://app.example.com/path", "https://app.example.com?a=1",
		"https://app.example.com#top", "https://user@app.example.com", "https://bad host",
	} {
		got, err := security.NormalizeOrigins([]string{"https://ok.example.com", raw})
		if err == nil || got != nil || !strings.Contains(err.Error(), "is not an origin") {
			t.Errorf("NormalizeOrigins(%q) = %q, %v; want an error and no list", raw, got, err)
		}
	}
}

func TestOriginAllowed(t *testing.T) {
	trusted := []string{"https://partner.example.net"}
	tests := []struct {
		name, site, origin string
		want               bool
	}{
		{"no headers, as curl sends", "", "", true},
		{"started by the user", "none", "", true},
		{"same-origin", "same-origin", "", true},
		{"same-origin with a null Origin", "same-origin", "null", true},
		{"its own Origin", "", "http://app.example.com", true},
		{"its own Origin in another case", "", "HTTP://App.Example.com", true},
		{"a trusted Origin on another site", "cross-site", "https://Partner.example.net", true},
		{"cross-site", "cross-site", "", false},
		{"cross-site in another case", "Cross-Site", "", false},
		{"same-site", "same-site", "", false},
		{"null Origin", "", "null", false},
		{"another Origin", "", "https://evil.example.org", false},
		{"another Origin that starts like a trusted one", "", "https://partner.example.net.evil.org", false},
		{"its own host with another scheme", "", "https://app.example.com", false},
		{"its own host with another port", "", "http://app.example.com:8080", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://app.example.com/save", nil)
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			if got := security.OriginAllowed(r, trusted); got != tt.want {
				t.Fatalf("OriginAllowed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOriginAllowedComparesTheSchemeOverTLS(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "https://app.example.com/save", nil)
	r.Header.Set("Origin", "https://app.example.com")
	if !security.OriginAllowed(r, nil) {
		t.Error("the app's own https origin was refused")
	}
	r.Header.Set("Origin", "http://app.example.com")
	if security.OriginAllowed(r, nil) {
		t.Error("the plain http origin was allowed to an https app")
	}
}

func TestKeyMiddlewareHandsTheKeyToTheRequest(t *testing.T) {
	for _, key := range [][]byte{[]byte("a key"), nil} {
		var got []byte
		handler := security.KeyMiddleware(key)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = security.KeyFrom(r)
		}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if string(got) != string(key) {
			t.Errorf("KeyFrom = %q, want %q", got, key)
		}
	}
}

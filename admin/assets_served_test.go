package admin_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"testing"
)

func TestEveryAdminAssetIsServedAtItsContentHash(t *testing.T) {
	handler := buildAdminHandler(t)
	tests := []struct{ name, ext, contentType string }{
		{"widgets", ".js", "text/javascript; charset=utf-8"},
		{"bulk", ".js", "text/javascript; charset=utf-8"},
		{"nav", ".js", "text/javascript; charset=utf-8"},
		{"admin", ".css", "text/css; charset=utf-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.ext, func(t *testing.T) {
			file, err := os.ReadFile("assets/" + tt.name + tt.ext)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(file)
			url := fmt.Sprintf("/admin/_assets/%s.%x%s", tt.name, sum[:8], tt.ext)
			response := doRequest(t, handler, http.MethodGet, url, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", url, response.Code)
			}
			if !bytes.Equal(response.Body.Bytes(), file) {
				t.Errorf("%s does not serve the file's exact bytes", url)
			}
			for name, want := range map[string]string{
				"Content-Type":           tt.contentType,
				"Cache-Control":          "public, max-age=31536000, immutable",
				"X-Content-Type-Options": "nosniff",
			} {
				if got := response.Header().Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

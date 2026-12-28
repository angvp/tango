package accounts_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestTheAccountsStylesheetIsServedAtItsContentHash(t *testing.T) {
	file, err := os.ReadFile("assets/accounts.css")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(file)
	url := fmt.Sprintf("/accounts/_assets/accounts.%x.css", sum[:8])

	handler, _ := buildRegisterTestHandler(t)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, url, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", url, response.Code)
	}
	if !bytes.Equal(response.Body.Bytes(), file) {
		t.Errorf("%s does not serve the file's exact bytes", url)
	}
	for name, want := range map[string]string{
		"Content-Type":           "text/css; charset=utf-8",
		"Cache-Control":          "public, max-age=31536000, immutable",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := response.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

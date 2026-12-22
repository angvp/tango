package admin_test

import (
	"net/http"
	"strings"
	"testing"
)

// Every admin page a GET shows answers a HEAD the same way, for the monitors
// and link checkers that send one.
func TestAdminPagesAnswerHEADAsGET(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Widget", 2)
	for _, path := range []string{
		"/admin/", "/admin/login/", crudBasePath, crudBasePath + "new/", crudBasePath + "1/", crudBasePath + "1/delete/", crudBasePath + "999/",
	} {
		for name, token := range map[string]string{"signed in": testSessionToken, "signed out": ""} {
			get := signedRequest(handler, http.MethodGet, path, token, nil)
			head := signedRequest(handler, http.MethodHead, path, token, nil)
			if get.Code == http.StatusMethodNotAllowed || head.Code != get.Code {
				t.Errorf("%s %s: HEAD = %d, GET = %d", name, path, head.Code, get.Code)
			}
			for _, header := range []string{"Content-Type", "Location", "Cache-Control", "Allow"} {
				if head.Header().Get(header) != get.Header().Get(header) {
					t.Errorf("%s %s: %s = %q on HEAD, %q on GET", name, path, header, head.Header().Get(header), get.Header().Get(header))
				}
			}
		}
	}
}

// A HEAD shows nobody the outcome of the last action, so the next GET still does.
func TestAHEADLeavesTheFlashForTheNextPage(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Widget", 2)
	flash := mustFlash(t, signedRequest(handler, http.MethodPost, crudBasePath+"1/delete/", testSessionToken, map[string][]string{}))
	if head := signedRequest(handler, http.MethodHead, crudBasePath, testSessionToken, nil, flash); head.Code != http.StatusOK || flashClearedBy(head) {
		t.Fatalf("HEAD = %d, cleared the flash = %v", head.Code, flashClearedBy(head))
	}
	if get := signedRequest(handler, http.MethodGet, crudBasePath, testSessionToken, nil, flash); !flashClearedBy(get) || !strings.Contains(get.Body.String(), "deleted") {
		t.Fatal("the GET after a HEAD does not show the outcome")
	}
}

func TestAHEADDeletesNothing(t *testing.T) {
	handler, sqlDB := buildProductAdmin(t)
	seedProduct(t, sqlDB, "Widget", 2)
	signedRequest(handler, http.MethodHead, crudBasePath+"1/delete/", testSessionToken, nil)
	if get := signedRequest(handler, http.MethodGet, crudBasePath+"1/", testSessionToken, nil); get.Code != http.StatusOK {
		t.Fatalf("the row answers %d after a HEAD on its delete page, want 200", get.Code)
	}
}

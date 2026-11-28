package adminregistry

import (
	"errors"
	"testing"
)

func TestAddPageKeepsRegistrationOrderAndRefusesARepeatedPath(t *testing.T) {
	r := &Registry{}
	for _, path := range []string{"reports", "audit"} {
		if err := r.AddPage(PageEntry{Path: path}); err != nil {
			t.Fatalf("add %s: %v", path, err)
		}
	}
	if err := r.AddPage(PageEntry{Path: "reports"}); !errors.Is(err, ErrDuplicatePage) {
		t.Fatalf("repeated path: error = %v, want ErrDuplicatePage", err)
	}
	pages := r.Pages()
	if len(pages) != 2 || pages[0].Path != "reports" || pages[1].Path != "audit" {
		t.Fatalf("pages = %+v, want reports then audit", pages)
	}
	pages[0].Path = "changed"
	if r.Pages()[0].Path != "reports" {
		t.Fatal("Pages shares its slice with the registry")
	}
}

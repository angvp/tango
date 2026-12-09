package tango_test

import (
	"bytes"
	"html/template"
	"net/http"
	"testing"

	"github.com/angvp/tango"
)

func TestURLFuncBuildsLinksAndFailsOnErrors(t *testing.T) {
	registry, err := tango.BuildRegistry(tango.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Routes().Include("/books", tango.URLs{
		tango.Path(http.MethodGet, "/", func(*tango.Context) error { return nil }, tango.Name("list")),
		tango.Path(http.MethodGet, "/{id}/", func(*tango.Context) error { return nil }, tango.Name("detail")),
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	reverser, err := registry.Routes().Reverser()
	if err != nil {
		t.Fatal(err)
	}

	tmpl := template.Must(template.New("links").Funcs(tango.URLFunc(reverser)).Parse(
		`<a href="{{url "books:list"}}">all</a> <a href="{{url "books:detail" "id" .ID}}">one</a>`,
	))
	var out bytes.Buffer
	if err := tmpl.Execute(&out, struct{ ID int }{ID: 42}); err != nil {
		t.Fatal(err)
	}
	want := `<a href="/books/">all</a> <a href="/books/42/">one</a>`
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}

	for _, bad := range []string{
		`{{url "books:unknown"}}`,
		`{{url "books:detail"}}`,
		`{{url "books:detail" "id"}}`,
		`{{url "books:detail" 123 42}}`,
	} {
		badTmpl := template.Must(template.New("bad").Funcs(tango.URLFunc(reverser)).Parse(bad))
		var buf bytes.Buffer
		if err := badTmpl.Execute(&buf, nil); err == nil {
			t.Fatalf("expected error for %s, got %q", bad, buf.String())
		}
	}
}

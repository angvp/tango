package forms_test

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/angvp/tango"
	"github.com/angvp/tango/csrf"
	"github.com/angvp/tango/forms"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/i18n/i18ntest"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/storage"
	"github.com/angvp/tango/storagetest"
)

// serve runs view on one request, through a real tanGO router.
func serve(t *testing.T, request *http.Request, view tango.View) *httptest.ResponseRecorder {
	t.Helper()
	registry, err := tango.BuildRegistry(tango.Config{InstalledApps: []tango.App{tango.NewApp("site", func(r *tango.Registry) error {
		return r.Routes().Include("/", tango.URLs{tango.Path(request.Method, "/", view)})
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.RunRegistration(); err != nil {
		t.Fatal(err)
	}
	handler, err := registry.Routes().Handler()
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func post(values url.Values) *http.Request {
	request := httptest.NewRequest("POST", "/", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// read reads values with d and fails the test when the request is refused.
func read[T any](t *testing.T, d *forms.Definition[T], values url.Values) *forms.Form[T] {
	t.Helper()
	form, err := readRequest(t, d, post(values))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return form
}

func readRequest[T any](t *testing.T, d *forms.Definition[T], request *http.Request) (form *forms.Form[T], err error) {
	t.Helper()
	serve(t, request, func(ctx *tango.Context) error {
		form, err = d.Read(ctx)
		return nil
	})
	return form, err
}

type everything struct {
	Name     string        `form:"name" check:"required,min=2,max=10"`
	Password string        `form:"password,raw"`
	Email    string        `form:"email" check:"email"`
	Quantity int           `form:"quantity" check:"min=1,max=9"`
	Stock    *int          `form:"stock" check:"min=1"`
	Price    model.Decimal `form:"price"`
	Ratio    float64       `form:"ratio" check:"max=1.5"`
	Day      model.Date    `form:"day"`
	Size     string        `form:"size" check:"oneof=s m l"`
	Colors   []string      `form:"colors" check:"min=1,max=2,oneof=red green blue"`
	News     bool          `form:"news"`
	Terms    *bool         `form:"terms" check:"required"`
	Note     *string       `form:"note" check:"max=5"`
	Ignored  string
}

var everythingForm = forms.Define[everything]()

func valid() url.Values {
	return url.Values{
		"name": {" Ana "}, "password": {" p "}, "email": {"ana@example.com"}, "quantity": {" 3 "}, "stock": {""},
		"price": {"12.50"}, "ratio": {"0.5"}, "day": {"2026-12-30"}, "size": {"m"}, "colors": {"red", "blue"},
		"news": {"on"}, "terms": {"true"}, "note": {""}, "Ignored": {"x"}, "other": {"y"},
	}
}

func TestReadFillsTheStruct(t *testing.T) {
	form := read(t, everythingForm, valid())
	if !form.Valid() {
		t.Fatalf("errors: %v", form.Errors())
	}
	v := form.Values
	if v.Name != "Ana" || v.Password != " p " || v.Email != "ana@example.com" || v.Quantity != 3 || v.Stock != nil ||
		v.Price.String() != "12.50" || v.Ratio != 0.5 || v.Day.String() != "2026-12-30" || v.Size != "m" ||
		strings.Join(v.Colors, " ") != "red blue" || !v.News || v.Terms == nil || !*v.Terms || v.Note != nil || v.Ignored != "" {
		t.Errorf("values: %+v", v)
	}
}

func TestReadChecksEachField(t *testing.T) {
	for _, tc := range []struct {
		field string
		sent  []string
		want  string
	}{
		{"name", []string{"   "}, "This field is required."},
		{"name", nil, "This field is required."},
		{"name", []string{"a"}, "Must have 2 or more characters."},
		{"name", []string{"aaaaaaaaaaa"}, "Must have 10 or fewer characters."},
		{"name", []string{"a\x00b"}, "Enter a valid value."},
		{"name", []string{"a\xffb"}, "Enter a valid value."},
		{"name", []string{"aaaa\r\nbbbbb"}, ""}, // a line break counts once
		{"email", []string{"nope"}, "Enter an email address."},
		{"quantity", []string{"abc"}, "Enter a valid value."},
		{"quantity", []string{""}, "Must be 1 or more."}, // an empty number is 0
		{"quantity", []string{"10"}, "Must be 9 or less."},
		{"stock", []string{"0"}, "Must be 1 or more."},
		{"price", []string{"1,5"}, "Enter a valid value."},
		{"ratio", []string{"NaN"}, "Enter a valid value."},
		{"ratio", []string{"2"}, "Must be 1.5 or less."},
		{"day", []string{"30/12/2026"}, "Enter a valid value."},
		{"day", []string{""}, ""},
		{"size", []string{"xl"}, "Choose one of the options."},
		{"colors", nil, "Choose 1 or more."},
		{"colors", []string{"red", "green", "blue"}, "Choose 2 or fewer."},
		{"colors", []string{"pink"}, "Choose one of the options."},
		{"news", nil, ""},
		{"terms", nil, "This field is required."},
		{"terms", []string{"false"}, "This field is required."},
	} {
		values := valid()
		values[tc.field] = tc.sent
		form := read(t, everythingForm, values)
		if got := form.Error(tc.field); got != tc.want {
			t.Errorf("%s = %q: error %q, want %q", tc.field, tc.sent, got, tc.want)
		}
		if n := len(form.Errors()); (tc.want == "") != form.Valid() || n > 1 {
			t.Errorf("%s = %q: errors %v", tc.field, tc.sent, form.Errors())
		}
	}
}

func TestAnUnreadableValueIsShownAgain(t *testing.T) {
	values := valid()
	values.Set("quantity", "abc")
	form := read(t, everythingForm, values)
	if form.Values.Quantity != 0 || form.Text("quantity") != "abc" {
		t.Errorf("quantity %d, text %q", form.Values.Quantity, form.Text("quantity"))
	}
	if html := string(form.Input("quantity")); !strings.Contains(html, `value="abc"`) {
		t.Errorf("input: %s", html)
	}
}

func TestAddError(t *testing.T) {
	form := read(t, everythingForm, valid())
	form.AddError("email", "taken")
	form.AddError("email", "second")
	form.AddError("", "Try again.")
	if form.Valid() || form.Error("email") != "taken" || form.Error("") != "Try again." || len(form.Errors()) != 2 {
		t.Errorf("errors: %v", form.Errors())
	}
	mustPanic(t, "no field", func() { form.AddError("emial", "x") })
	mustPanic(t, "no field", func() { form.Error("emial") })
}

func mustPanic(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		if got, _ := recover().(string); !strings.Contains(got, want) {
			t.Errorf("panic %q, want one with %q", got, want)
		}
	}()
	f()
}

func TestMessages(t *testing.T) {
	type contact struct {
		Name string `form:"name" check:"required,max=3"`
		City string `form:"city" check:"required"`
	}
	d := forms.Define[contact](forms.WithMessages(forms.Messages{
		"required": "Obligatorio.", "name.required": "Escribe tu nombre.", "max_length": "Máximo %s, 100% seguro.",
	}))
	form := read(t, d, url.Values{})
	if form.Error("name") != "Escribe tu nombre." || form.Error("city") != "Obligatorio." {
		t.Errorf("errors: %v", form.Errors())
	}
	if form := read(t, d, url.Values{"name": {"abcd"}, "city": {"x"}}); form.Error("name") != "Máximo 3, 100% seguro." {
		t.Errorf("errors: %v", form.Errors())
	}
}

func TestMessagesFromTheCatalog(t *testing.T) {
	i18ntest.Isolate(t)
	i18n.RegisterCatalog("es", map[string]string{"forms.min": "Al menos %s.", "forms.required": "Falta."})
	values := valid()
	values.Set("quantity", "0")
	values.Del("name")
	request := post(values)
	request = request.WithContext(i18n.WithLocale(request.Context(), "es"))
	form, err := readRequest(t, everythingForm, request)
	if err != nil {
		t.Fatal(err)
	}
	if form.Error("quantity") != "Al menos 1." || form.Error("name") != "Falta." {
		t.Errorf("errors: %v", form.Errors())
	}
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var status *tango.Error
	if !errors.As(err, &status) {
		t.Fatalf("not a status error: %v", err)
	}
	return status.Status
}

func TestReadRefusesWhatIsNotTheForm(t *testing.T) {
	raw := func(contentType, body string) *http.Request {
		request := httptest.NewRequest("POST", "/", strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		return request
	}
	const encoded = "application/x-www-form-urlencoded"
	limited := raw(encoded, "name="+strings.Repeat("a", 100))
	limited.Body = http.MaxBytesReader(nil, limited.Body, 10)
	for name, tc := range map[string]struct {
		request *http.Request
		want    int
	}{
		"json":       {raw("application/json", "{}"), 415},
		"no type":    {raw("", "name=a"), 415},
		"multipart":  {raw("multipart/form-data; boundary=x", "--x--"), 415},
		"bad escape": {raw(encoded, "name=%zz"), 400},
		"semicolon":  {raw(encoded, "name=a;b=c"), 400},
		"limit":      {limited, 413},
		"huge":       {raw(encoded, "name="+strings.Repeat("a", 11<<20)), 413},
	} {
		if _, err := readRequest(t, everythingForm, tc.request); err == nil || statusOf(t, err) != tc.want {
			t.Errorf("%s: %v, want %d", name, err, tc.want)
		}
	}
	// The query is not the form.
	request := post(url.Values{})
	request.URL.RawQuery = "name=Ana"
	if form, err := readRequest(t, everythingForm, request); err != nil || form.Error("name") == "" {
		t.Errorf("a query value filled the form: %v", err)
	}
}

func TestDefineRefusesWhatCannotWork(t *testing.T) {
	store := storagetest.NewMemory()
	rules := map[string]storage.PutOptions{"logo": {MaxSize: 10}}
	type logo struct {
		Logo *storage.UploadedFile `form:"logo"`
	}
	type name struct {
		Name string `form:"name" check:"required"`
	}
	for want, define := range map[string]func(){
		"a form is a struct": func() { forms.Define[string]() },
		"no field has a form tag": func() {
			forms.Define[struct{ Name string }]()
		},
		"no form tag": func() {
			forms.Define[struct {
				A string `form:"a"`
				B string `check:"required"`
			}]()
		},
		"would do nothing": func() {
			forms.Define[struct {
				A string `form:"a"`
				B []name
			}]()
		},
		"already named": func() {
			forms.Define[struct {
				A string `form:"a"`
				B string `form:"a"`
			}]()
		},
		"must be exported": func() {
			forms.Define[struct {
				a string `form:"a"`
			}]()
		},
		"is not a field name": func() {
			forms.Define[struct {
				A string `form:"a.b"`
			}]()
		},
		"unknown option": func() {
			forms.Define[struct {
				A string `form:"a,trim"`
			}]()
		},
		"raw fits only": func() {
			forms.Define[struct {
				A int `form:"a,raw"`
			}]()
		},
		"not from two": func() {
			forms.Define[struct {
				A int `form:"a" path:"a"`
			}]()
		},
		"cannot be read": func() {
			forms.Define[struct {
				A map[string]string `form:"a"`
			}]()
		},
		"unknown check rule": func() {
			forms.Define[struct {
				A string `form:"a" check:"nope"`
			}]()
		},
		"use a pointer": func() {
			forms.Define[struct {
				A bool `form:"a" check:"required"`
			}]()
		},
		"use WithFiles":        func() { forms.Define[logo](forms.WithCSRF()) },
		"needs WithCSRF":       func() { forms.Define[logo](forms.WithFiles(store, rules)) },
		"WithFiles names":      func() { forms.Define[name](forms.WithFiles(store, rules), forms.WithCSRF()) },
		"WithToken needs":      func() { forms.Define[name](forms.WithToken("t", nil)) },
		"is the token's field": func() { forms.Define[name](forms.WithToken("name", func(*http.Request, string) bool { return true })) },
		"names no field":       func() { forms.Define[name](forms.WithMessages(forms.Messages{"nmae.required": "x"})) },
		"names no rule":        func() { forms.Define[name](forms.WithMessages(forms.Messages{"requird": "x"})) },
		"has no limit":         func() { forms.Define[name](forms.WithMessages(forms.Messages{"required": "%s"})) },
	} {
		mustPanic(t, want, define)
	}
}

func TestAnEmbeddedStructAddsItsFields(t *testing.T) {
	type Base struct {
		Name string `form:"name" check:"required"`
	}
	form := read(t, forms.Define[struct {
		Base
		Age int `form:"age"`
	}](), url.Values{"name": {"Ana"}, "age": {"3"}})
	if !form.Valid() || form.Values.Name != "Ana" || form.Values.Age != 3 {
		t.Errorf("%+v %v", form.Values, form.Errors())
	}
}

func TestTokenOnAFormWithoutFiles(t *testing.T) {
	type name struct {
		Name string `form:"name"`
	}
	d := forms.Define[name](forms.WithToken("t", func(r *http.Request, token string) bool { return token == "good" }))
	if _, err := readRequest(t, d, post(url.Values{"t": {"bad"}})); err == nil || statusOf(t, err) != 403 {
		t.Errorf("wrong token: %v", err)
	}
	if form := read(t, d, url.Values{"t": {"good"}, "name": {"a"}}); form.Values.Name != "a" {
		t.Errorf("%+v", form.Values)
	}
}

// Files.

type profile struct {
	Name string                `form:"name" check:"required"`
	Logo *storage.UploadedFile `form:"logo" check:"required"`
	Doc  *storage.UploadedFile `form:"doc"`
}

type countingStore struct {
	storage.Store
	stored, deleted int
	failDelete      bool
}

func (s *countingStore) Put(ctx context.Context, r io.Reader, o storage.PutOptions) (storage.Object, error) {
	object, err := s.Store.Put(ctx, r, o)
	if err == nil {
		s.stored++
	}
	return object, err
}

func (s *countingStore) Delete(ctx context.Context, key string) error {
	if s.failDelete {
		return errors.New("offline")
	}
	s.deleted++
	return s.Store.Delete(ctx, key)
}

type part struct{ name, filename, body string }

func upload(t *testing.T, parts ...part) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, p := range parts {
		var w io.Writer
		var err error
		if p.filename != "" {
			w, err = writer.CreateFormFile(p.name, p.filename)
		} else {
			w, err = writer.CreateFormField(p.name)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, p.body)
	}
	_ = writer.Close()
	request := httptest.NewRequest("POST", "/", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func profileForm(store storage.Store) *forms.Definition[profile] {
	return forms.Define[profile](
		forms.WithFiles(store, map[string]storage.PutOptions{
			"logo": {MaxSize: 2048, AllowedTypes: []string{"text/plain; charset=utf-8", "text/plain"}}, "doc": {MaxSize: 2048},
		}),
		forms.WithToken("token", func(r *http.Request, token string) bool { return token == "good" }))
}

func TestFiles(t *testing.T) {
	token := part{"token", "", "good"}
	name := part{"name", "", "Ana"}
	logo := part{"logo", "logo.txt", "hello"}
	for label, tc := range map[string]struct {
		parts   []part
		errors  map[string]string
		deleted int
	}{
		"valid":           {[]part{token, name, logo}, nil, 0},
		"another field":   {[]part{token, logo}, map[string]string{"name": "This field is required."}, 1},
		"no file":         {[]part{token, name, {"logo", "", ""}}, map[string]string{"logo": "This field is required."}, 0},
		"too large":       {[]part{token, name, {"logo", "l.txt", strings.Repeat("a", 3000)}}, map[string]string{"logo": "The file is too large. The limit is 2 KB."}, 0},
		"type":            {[]part{token, name, {"logo", "l.png", "\x89PNG\x0D\x0A\x1A\x0A"}}, map[string]string{"logo": "This kind of file is not accepted."}, 0},
		"other's refusal": {[]part{token, name, logo, {"doc", "d", strings.Repeat("a", 3000)}}, map[string]string{"doc": "The file is too large. The limit is 2 KB."}, 1},
	} {
		store := &countingStore{Store: storagetest.NewMemory()}
		form, err := readRequest(t, profileForm(store), upload(t, tc.parts...))
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		got := form.Errors()
		if len(got) != len(tc.errors) {
			t.Errorf("%s: errors %v", label, got)
		}
		for field, want := range tc.errors {
			if got[field] != want {
				t.Errorf("%s: %s: %q, want %q", label, field, got[field], want)
			}
		}
		if store.deleted != tc.deleted || (form.Values.Logo != nil) != form.Valid() {
			t.Errorf("%s: deleted %d, logo %v", label, store.deleted, form.Values.Logo)
		}
	}
}

func TestDiscard(t *testing.T) {
	for _, failing := range []bool{false, true} {
		store := &countingStore{Store: storagetest.NewMemory(), failDelete: failing}
		request := upload(t, part{"token", "", "good"}, part{"name", "", "Ana"}, part{"logo", "l.txt", "hello"})
		serve(t, request, func(ctx *tango.Context) error {
			form, err := profileForm(store).Read(ctx)
			if err != nil || !form.Valid() || form.Values.Logo.Filename != "l.txt" {
				t.Fatalf("%v %v", form, err)
			}
			form.AddError("name", "taken")
			form.Discard(ctx)
			form.Discard(ctx) // nothing is left to delete
			if form.Values.Logo != nil {
				t.Error("the file is still in Values")
			}
			return nil
		})
		if want := map[bool]int{false: 1, true: 0}[failing]; store.deleted != want {
			t.Errorf("deleted %d, want %d", store.deleted, want)
		}
	}
}

type brokenStore struct{ storage.Store }

func (brokenStore) Put(context.Context, io.Reader, storage.PutOptions) (storage.Object, error) {
	return storage.Object{}, errors.New("disk is full")
}

func TestFilesRequestsThatAreRefused(t *testing.T) {
	token, logo := part{"token", "", "good"}, part{"logo", "l.txt", "hello"}
	cut := upload(t, token, logo)
	body, _ := io.ReadAll(cut.Body)
	cut.Body = io.NopCloser(bytes.NewReader(body[:len(body)-40]))
	limited := upload(t, token, logo)
	limited.Body = http.MaxBytesReader(nil, limited.Body, 300)
	for label, tc := range map[string]struct {
		request *http.Request
		want    int
	}{
		"wrong token":        {upload(t, part{"token", "", "bad"}, logo), 403},
		"late token":         {upload(t, logo, token), 403},
		"not multipart":      {post(url.Values{"token": {"good"}, "name": {"Ana"}}), 415},
		"an undeclared file": {upload(t, token, part{"x", "x.txt", "hello"}), 400},
		"two files":          {upload(t, token, logo, logo), 400},
		"cut":                {cut, 400},
		"limit":              {limited, 413},
		"a long text":        {upload(t, token, part{"name", "", strings.Repeat("a", 70<<10)}), 413},
	} {
		store := &countingStore{Store: storagetest.NewMemory()}
		_, err := readRequest(t, profileForm(store), tc.request)
		if err == nil || statusOf(t, err) != tc.want {
			t.Errorf("%s: %v, want %d", label, err, tc.want)
		}
		if store.stored != store.deleted {
			t.Errorf("%s: %d files left behind", label, store.stored-store.deleted)
		}
	}
	_, err := readRequest(t, profileForm(brokenStore{}), upload(t, token, logo))
	var status *tango.Error
	if err == nil || errors.As(err, &status) {
		t.Errorf("a failed store must stay a server error, got %v", err)
	}
}

func TestWithCSRF(t *testing.T) {
	secret := bytes.Repeat([]byte("k"), 32)
	store := storagetest.NewMemory()
	type file struct {
		Logo *storage.UploadedFile `form:"logo"`
	}
	d := forms.Define[file](forms.WithCSRF(csrf.WithSecret(secret)), forms.WithFiles(store, map[string]storage.PutOptions{"logo": {MaxSize: 100}}))

	var token string
	protect := csrf.Protect(csrf.WithSecret(secret))
	recorder := httptest.NewRecorder()
	protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { token = csrf.Token(r.Context()) })).
		ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	for sent, want := range map[string]bool{token: true, "forged": false} {
		request := upload(t, part{csrf.FieldName, "", sent}, part{"logo", "l.txt", "hi"})
		for _, cookie := range recorder.Result().Cookies() {
			request.AddCookie(cookie)
		}
		form, err := readRequest(t, d, request)
		if (err == nil) != want || (want && form.Values.Logo == nil) {
			t.Errorf("token %q: %v", sent, err)
		}
	}
}

func execute(t *testing.T, text string, data any) (string, error) {
	t.Helper()
	var out strings.Builder
	err := template.Must(template.New("t").Parse(text)).Execute(&out, data)
	return out.String(), err
}

package gcs_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/angvp/tango/storage"
)

var pngHead = []byte("\x89PNG\r\n\x1a\n")

func formWithLogo(t *testing.T, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("name", "Acme"); err != nil {
		t.Fatal(err)
	}
	file, err := w.CreateFormFile("logo", "acme.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/form/", &body)
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r
}

func TestReadFormStoresTheFileInTheBucket(t *testing.T) {
	server := newFake(t)
	s := newStore(t, server.URL(), "")
	opts := storage.FormOptions{Files: map[string]storage.PutOptions{"logo": {MaxSize: 1 << 20, AllowedTypes: []string{"image/png"}}}}

	form, err := storage.ReadForm(s, formWithLogo(t, append(append([]byte{}, pngHead...), 'x')), opts)

	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	if form.Values.Get("name") != "Acme" {
		t.Errorf("name = %q, want Acme", form.Values.Get("name"))
	}
	logo, ok := form.Files["logo"]
	if !ok {
		t.Fatal("no stored logo")
	}
	if _, err := server.GetObject(testBucket, logo.Key); err != nil {
		t.Fatalf("no object %q in the bucket: %v", logo.Key, err)
	}
}

func TestReadFormLeavesNothingInTheBucketWhenAFileIsRefused(t *testing.T) {
	server := newFake(t)
	s := newStore(t, server.URL(), "")
	opts := storage.FormOptions{Files: map[string]storage.PutOptions{"logo": {MaxSize: 1 << 20, AllowedTypes: []string{"image/jpeg"}}}}

	form, err := storage.ReadForm(s, formWithLogo(t, append(append([]byte{}, pngHead...), 'x')), opts)

	if !errors.Is(err, storage.ErrFileRefused) || !errors.Is(err, storage.ErrTypeNotAllowed) {
		t.Fatalf("err = %v, want ErrFileRefused wrapping ErrTypeNotAllowed", err)
	}
	if form.Values.Get("name") != "Acme" {
		t.Errorf("name = %q, want the text kept to show the form again", form.Values.Get("name"))
	}
	objects, _, err := server.ListObjects(testBucket, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 0 {
		t.Fatalf("objects = %d, want nothing left", len(objects))
	}
}

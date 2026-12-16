package s3_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/angvp/tango/storage"
)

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
	fake, server := newFakeS3(t, testBucket)
	s := newStore(t, server.URL, "", nil)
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
	if _, ok := fake.object(logo.Key); !ok {
		t.Fatalf("no object %q in the bucket", logo.Key)
	}
}

func TestReadFormLeavesNothingInTheBucketWhenAFileIsRefused(t *testing.T) {
	fake, server := newFakeS3(t, testBucket)
	s := newStore(t, server.URL, "", nil)
	opts := storage.FormOptions{Files: map[string]storage.PutOptions{"logo": {MaxSize: 1 << 20, AllowedTypes: []string{"image/jpeg"}}}}

	form, err := storage.ReadForm(s, formWithLogo(t, append(append([]byte{}, pngHead...), 'x')), opts)

	if !errors.Is(err, storage.ErrFileRefused) || !errors.Is(err, storage.ErrTypeNotAllowed) {
		t.Fatalf("err = %v, want ErrFileRefused wrapping ErrTypeNotAllowed", err)
	}
	if form.Values.Get("name") != "Acme" {
		t.Errorf("name = %q, want the text kept to show the form again", form.Values.Get("name"))
	}
	if objects, uploads, _ := fake.count(); objects != 0 || uploads != 0 {
		t.Fatalf("objects = %d, uploads = %d, want nothing left", objects, uploads)
	}
}

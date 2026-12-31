package storage_test

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango/storage"
	"github.com/angvp/tango/storagetest"
)

// A file cut short is refused, whatever its size: a small one ends inside the
// bytes Inspect reads to sniff its type.
func TestPutRefusesASourceCutShort(t *testing.T) {
	for _, size := range []int{1, 100, 511, 512, 5000} {
		cut := io.MultiReader(strings.NewReader(strings.Repeat("a", size)), failingReader{io.ErrUnexpectedEOF})
		_, err := storagetest.NewMemory().Put(t.Context(), cut, storage.PutOptions{MaxSize: 1 << 20})
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%d bytes and then a cut: %v, want an unexpected EOF", size, err)
		}
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

const cutBody = "--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"f.txt\"\r\n\r\nhello"

// A multipart body with no closing boundary was cut, so its file is not whole.
func TestAMultipartBodyWithoutItsEndIsRefused(t *testing.T) {
	request := func() *http.Request {
		r := httptest.NewRequest("POST", "/", strings.NewReader(cutBody))
		r.Header.Set("Content-Type", "multipart/form-data; boundary=b")
		return r
	}
	options := storage.PutOptions{MaxSize: 1 << 20}
	if file, err := storage.Upload(storagetest.NewMemory(), request(), storage.UploadOptions{PutOptions: options}); err == nil {
		t.Errorf("Upload stored %d bytes of a cut file", file.Size)
	}
	if form, err := storage.ReadForm(storagetest.NewMemory(), request(), storage.FormOptions{Files: map[string]storage.PutOptions{"file": options}}); err == nil {
		t.Errorf("ReadForm stored %d bytes of a cut file", form.Files["file"].Size)
	}
}

// The same cut made by a connection that closes halfway.
func TestAConnectionThatClosesHalfwayStoresNothing(t *testing.T) {
	result := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := storage.Upload(storagetest.NewMemory(), r, storage.UploadOptions{PutOptions: storage.PutOptions{MaxSize: 1 << 20}})
		result <- err
	}))
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Type: multipart/form-data; boundary=b\r\nContent-Length: 5000\r\n\r\n%s", cutBody)
	conn.Close()
	if err := <-result; err == nil {
		t.Error("a cut upload was stored")
	}
}

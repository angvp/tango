package admin_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/angvp/tango/storage"
)

func TestAdminFileFieldEditRefusesAFileAndKeepsTheOldOne(t *testing.T) {
	store := newRecordingStore()
	handler, db, cookie := fileAdmin(t, logoField(store))
	path, old := createWithLogo(t, handler, db, cookie, "acme")
	big := append(append([]byte{}, pngBytes...), make([]byte, 2<<20)...)

	response := submitFiles(t, handler, cookie, path, [][2]string{{"Name", "Typed name"}, {"Code", "acme"}}, upload{"Logo", "big.png", big})

	body := response.Body.String()
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "limit is 1 MiB") || !strings.Contains(body, `value="Typed name"`) {
		t.Fatalf("status = %d, want 422 with the reason and the typed name; body: %s", response.Code, body)
	}
	if rowLogo(t, db, "acme") != old || !store.has(t, old) {
		t.Fatalf("key = %q, want the old key %q and its object kept", rowLogo(t, db, "acme"), old)
	}
}

func TestAdminFileFieldEditForgedFormStoresNothing(t *testing.T) {
	store := newRecordingStore()
	handler, db, cookie := fileAdmin(t, logoField(store))
	path, _ := createWithLogo(t, handler, db, cookie, "acme")
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("csrf_token", "forged")
	part, _ := writer.CreateFormFile("Logo", "logo.png")
	_, _ = part.Write(pngBytes)
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, path, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.AddCookie(cookie)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden || store.puts != 1 {
		t.Fatalf("status = %d, puts = %d, want 403 and only the create's object", response.Code, store.puts)
	}
}

// afterPut runs a change to the database while an upload is being stored,
// which is between the edit reading the row and saving it.
type afterPut struct {
	*recordingStore
	then func()
}

func (s *afterPut) Put(ctx context.Context, r io.Reader, opts storage.PutOptions) (storage.Object, error) {
	object, err := s.recordingStore.Put(ctx, r, opts)
	if s.then != nil {
		s.then()
	}
	return object, err
}

func TestAdminFileFieldEditThatCannotSaveDeletesTheNewObject(t *testing.T) {
	tests := map[string]struct {
		statement string
		status    int
	}{
		"the row is gone":    {`DELETE FROM file_client`, http.StatusNotFound},
		"the database fails": {`ALTER TABLE file_client RENAME COLUMN name TO other_name`, http.StatusInternalServerError},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			store := &afterPut{recordingStore: newRecordingStore()}
			handler, db, cookie := fileAdmin(t, logoField(store))
			path, old := createWithLogo(t, handler, db, cookie, "acme")
			store.then = func() {
				if _, err := db.Exec(tc.statement); err != nil {
					t.Errorf("%s: %v", tc.statement, err)
				}
			}

			response := submitFiles(t, handler, cookie, path, [][2]string{{"Name", "Acme"}, {"Code", "acme"}}, upload{"Logo", "new.png", pngBytes})

			if response.Code != tc.status || store.puts != 2 || len(store.deleted) != 1 || store.deleted[0] == old {
				t.Fatalf("status = %d, puts = %d, deleted = %v, want %d and only the new object deleted", response.Code, store.puts, store.deleted, tc.status)
			}
		})
	}
}

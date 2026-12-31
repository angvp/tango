package documents

import (
	"html/template"
	"net/http"

	"github.com/angvp/tango"
	"github.com/angvp/tango/accounts"
	"github.com/angvp/tango/auth"
	"github.com/angvp/tango/forms"
	"github.com/angvp/tango/storage"
)

// uploadInput is the HTML form at /documents/new/: a file, and a name to show
// instead of the file's own.
type uploadInput struct {
	Name string                `form:"name" check:"max=255"`
	File *storage.UploadedFile `form:"file" check:"required"`
}

const tokenField = "csrf_token"

// uploadForm is defined where the store is known. The token goes first in the
// page, so a forged request is refused before its file is read.
func uploadForm(objects storage.Store, limits Limits) *forms.Definition[uploadInput] {
	return forms.Define[uploadInput](
		forms.WithFiles(objects, map[string]storage.PutOptions{
			"file": {MaxSize: limits.MaxFile, AllowedTypes: limits.Allowed},
		}),
		forms.WithToken(tokenField, func(r *http.Request, token string) bool {
			session := sessionToken(r)
			return session != "" && auth.VerifyCSRFToken(token, session)
		}),
		forms.WithMessages(forms.Messages{
			"file.required":  "Choose a file.",
			"file.file_type": "Only images and PDF files are accepted.",
		}),
	)
}

var uploadPage = template.Must(template.New("upload").Parse(`<!doctype html>
<html lang="en">
<title>Upload a file</title>
<h1>Upload a file</h1>
<form method="post" enctype="multipart/form-data">
  <input type="hidden" name="csrf_token" value="{{.Token}}">
  <p><label for="f-file">File</label> {{.Form.Input "file" "accept" "image/*,application/pdf"}}</p>
  {{with .Form.Error "file"}}<p id="f-file-err">{{.}}</p>{{end}}
  <p><label for="f-name">Name (optional)</label> {{.Form.Input "name"}}</p>
  {{with .Form.Error "name"}}<p id="f-name-err">{{.}}</p>{{end}}
  <p><button>Upload</button></p>
</form>
</html>
`))

func (h *handlers) uploadPage(ctx *tango.Context, status int, form *forms.Form[uploadInput]) error {
	return ctx.HTML(status, uploadPage, "upload", struct {
		Token string
		Form  *forms.Form[uploadInput]
	}{auth.DeriveCSRFToken(sessionToken(ctx.Request())), form})
}

func (h *handlers) newDocument(ctx *tango.Context) error {
	return h.uploadPage(ctx, http.StatusOK, h.form.New(uploadInput{}))
}

func (h *handlers) createDocument(ctx *tango.Context) error {
	owner, ok, err := currentAccountID(ctx, h.store)
	if err != nil || !ok {
		return h.refuse(ctx, err)
	}
	form, err := h.form.Read(ctx)
	if err != nil {
		return err
	}
	if !form.Valid() {
		return h.uploadPage(ctx, http.StatusUnprocessableEntity, form)
	}
	file := *form.Values.File
	if form.Values.Name != "" {
		file.Filename = form.Values.Name
	}
	if _, err := h.save(ctx, owner, file); err != nil {
		return err
	}
	return ctx.Redirect("/documents/")
}

// requireLogin sends a visitor without a session to the login page.
func (h *handlers) requireLogin(view tango.View) tango.View {
	return accounts.RequireLogin(h.store, accounts.DefaultSessionCookieName, "/accounts/login/", view)
}

func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(accounts.DefaultSessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

# Agent Recipe: HTML Forms

Use this when a page of the host has a form: contact, checkout, a post, a profile with a photo. Experimental package `github.com/angvp/tango/forms`.

Canonical files: `forms/forms.go`, `forms/read.go`, `forms/html.go`. Runnable proof: `examples/board/apps/web/views.go` (two forms) and `examples/uploads/apps/documents/page.go` (a file). Human guide: `docs/guides/forms.md`.

## Do

- Declare the form once with `forms.Define[Input](...)`, from a struct with `form:"name"` tags and the `check` rules of typed routes. A bad tag panics there. A form with files is defined in `Register`, where the store exists.
- In the `GET`, pass `def.New(Input{...})` to the template. In the `POST`: `form, err := def.Read(ctx)`; return `err`; add your own errors with `form.AddError`; if `!form.Valid()`, render the same page with that form and `422`; otherwise use `form.Values` and redirect.
- In the template, write the label and `{{with .Form.Error "name"}}<p id="f-name-err">{{.}}</p>{{end}}`, and let `{{.Form.Input "name" "class" "..."}}` or `{{.Form.Textarea "name"}}` write the control.
- Use a pointer for an optional number, and `*bool` with `required` for a box that must be ticked.
- Protect the form against CSRF: `csrf.Protect` for a plain one (`middleware.md`), and `forms.WithCSRF` or `forms.WithToken`, with the token as the first field, for one with files.
- Call `form.Discard(ctx)` when you refuse a form with files after `Read`, or when saving its row fails.

## Don't

- Don't read fields with `PostFormValue` and check them by hand.
- Don't trust `SetOptions` to validate: it only draws the `<select>`.
- Don't repeat in the template the limits the tags have; `Input` writes them.
- Don't put a visitor's text in an `x-*` or `hx-*` attribute.
- Don't use it for JSON: use `tango.JSONPath` (`routing.md`).

## Validate

- Test the `POST` with a refused field: status `422`, the message, and what was typed still in the page. Then the shared checklist: `docs/agents/checklist.md`.

# HTML forms

The `forms` package reads an HTML form into a struct, checks it, and writes its controls. It is experimental: any minor release may change it, until [its condition](../compatibility.md#experimental-features) is met.

You keep the page: the layout, the labels and where an error goes are your template's. For a JSON body, use [typed JSON routes](context-and-binding.md#typed-json-routes).

## A form from start to end

Declare the form once, from a struct:

```go
type ContactInput struct {
	Name    string `form:"name" check:"required,max=200"`
	Email   string `form:"email" check:"required,email"`
	Message string `form:"message" check:"required,max=5000"`
}

var contactForm = forms.Define[ContactInput]()
```

One View shows it, another reads it:

```go
func showContact(ctx *tango.Context) error {
	return render(ctx, http.StatusOK, contactForm.New(ContactInput{}))
}

func sendContact(ctx *tango.Context) error {
	form, err := contactForm.Read(ctx)
	if err != nil {
		return err // the request is not this form
	}
	if !form.Valid() {
		return render(ctx, http.StatusUnprocessableEntity, form)
	}
	if err := save(ctx, form.Values); err != nil {
		return err
	}
	return ctx.Redirect("/thanks/")
}
```

The template asks the form for each control:

```html
<form method="post">
  <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">

  <label for="f-email">Email</label>
  {{.Form.Input "email" "class" "field" "autocomplete" "email"}}
  {{with .Form.Error "email"}}<p id="f-email-err">{{.}}</p>{{end}}

  <label for="f-message">Message</label>
  {{.Form.Textarea "message" "rows" 5}}
  {{with .Form.Error "message"}}<p id="f-message-err">{{.}}</p>{{end}}

  <button>Send</button>
</form>
```

After a refused submission, `{{.Form.Input "email"}}` writes:

```html
<input id="f-email" name="email" aria-invalid="true" aria-describedby="f-email-err" type="email" value="ana@" required class="field" autocomplete="email">
```

A mistake in a tag, a rule or a message panics in `Define`, so the program does not start.

Without files, the token is checked by [`csrf.Protect`](csrf.md), as for any form.

## How values are read

| Field | What the form sends |
|---|---|
| A text | The spaces around it are removed, and each line break is one character. `form:"password,raw"` keeps the text as it was sent. |
| A number, `model.Date`, `model.Decimal`, or a type that reads itself from text | Its text form. |
| `bool` | A checkbox: `false` when it is not ticked. |
| `*bool` with `check:"required"` | A checkbox that must be ticked, such as accepting terms. |
| A pointer | `nil` when the field is empty. |
| A slice | The same name sent several times. |
| `*storage.UploadedFile` | [A file](#files). |

- **An empty field is checked too.** An empty `int` is `0`, so `check:"min=1"` refuses it. For an optional number, use a pointer: the rules skip `nil`.
- **A value that does not parse**, such as `abc` for a number, is an error of that field. The control shows it again as it was typed.
- The rules are the [checks](context-and-binding.md#checks) of typed routes: `required`, `min`, `max`, `oneof` and `email`.
- A field without a `form` tag is never filled, whatever the request sends. Embed a struct, by value, to share fields.

`Read` returns an error only when the request is not this form: a wrong token (`403`), a body that is too large (`413`), another kind of body (`415`) or a malformed one (`400`).

## Your own errors

For what a tag cannot say, add the error yourself, before you ask `Valid`:

```go
if form.Valid() && emailTaken(ctx, form.Values.Email) {
	form.AddError("email", "That address already has an account.")
}
if !form.Valid() {
	// show the page again
}
```

A field keeps its first error. The name `""` is the form as a whole: `form.AddError("", "Try again later.")` and `{{.Form.Error ""}}`.

`form.Errors()` returns them all by name, for a form with no page to show again:

```go
return &tango.Error{Status: http.StatusUnprocessableEntity, Message: "check the form", Fields: form.Errors()}
```

## Changing the messages

Messages are in English. Change them by rule, or by field and rule; the most specific one is used:

```go
var contactForm = forms.Define[ContactInput](forms.WithMessages(forms.Messages{
	"required":      "Este campo es obligatorio.",
	"name.required": "Escribe tu nombre.",
	"max_length":    "Máximo %s caracteres.",
}))
```

`%s` is the rule's limit.

| Key | English text |
|---|---|
| `required` | This field is required. |
| `min`, `max` (a number) | Must be %s or more. / Must be %s or less. |
| `min_length`, `max_length` (a text) | Must have %s or more characters. / Must have %s or fewer characters. |
| `min_items`, `max_items` (a list) | Choose %s or more. / Choose %s or fewer. |
| `oneof` | Choose one of the options. |
| `email` | Enter an email address. |
| `invalid` | Enter a valid value. |
| `file_too_large` | The file is too large. The limit is %s. |
| `file_type` | This kind of file is not accepted. |

In a site with several languages, leave a rule out of the map and put it in the [`i18n`](i18n.md) catalogs as `forms.required`, `forms.max_length` and so on. A catalog has one text per rule, not per field.

## The controls

`Input` follows the field's type:

| Field | Control |
|---|---|
| A text | `type="text"`, or `email` with that rule, with `minlength` and `maxlength` |
| A number or `model.Decimal` | `type="number"`, with `min` and `max` |
| `model.Date` | `type="date"` |
| `bool`, `*bool` | `type="checkbox"` |
| `oneof` | `<select>` |
| A slice | `<select multiple>` |
| `*storage.UploadedFile` | `type="file"` |

- **Attributes** go after the name, in pairs: `{{.Form.Input "name" "class" "field" "autofocus" true}}`. `true` writes the name alone and `false` leaves it out.
- **`"type"` replaces the type:** `{{.Form.Input "id" "type" "hidden"}}`, `{{.Form.Input "password" "type" "password"}}`. The value of a password is never written.
- **`"id"` replaces the default**, `f-` and the field's name. The element that shows the error has that id and `-err`. Give an `id` when two forms of one page share a field name.
- **Everything is escaped as text.** Do not put a visitor's text in an attribute that runs as code, such as `x-data` or `hx-on`. Attributes starting with `on`, and `style`, are refused.
- `{{.Form.Text "size"}}` is the value alone, for a control you write by hand, such as radio buttons.

A `<select>` shows the values of `oneof`. For other labels, or rows of the database, set the options in the View, in both the one that shows the form and the one that shows it again:

```go
form.SetOptions("genre", []forms.Choice{{Value: 1, Label: "Novel"}, {Value: 2, Label: "Essay"}})
```

`SetOptions` only draws. A request can send any value, so let a foreign key, or a check of yours, refuse one that does not exist.

## Files

```go
type ProfileInput struct {
	Name string                `form:"name" check:"required,max=100"`
	Logo *storage.UploadedFile `form:"logo"`
}

form := forms.Define[ProfileInput](
	forms.WithFiles(objects, map[string]storage.PutOptions{
		"logo": {MaxSize: 2 << 20, AllowedTypes: []string{"image/png", "image/jpeg"}},
	}),
	forms.WithCSRF(csrf.WithSecret(secret)),
)
```

Define it where the store exists, such as an app's `Register`. In the template, the form needs `enctype="multipart/form-data"` and **the token as its first field**.

- **The token check is required.** `csrf.Protect` does not read an upload, so [exempt the route](csrf.md#multipart-forms) there and give `WithCSRF` the same options. `WithToken(field, check)` is for a token of your own. A wrong token is refused before any file is read.
- **When a field is refused, the stored files are deleted** and `Logo` is `nil`. A browser cannot fill a file field again, so the visitor chooses the file again.
- **When you refuse the form later, call `form.Discard(ctx)`.** That includes an error you add with `AddError` and a row that could not be saved. Otherwise the file stays in the store with nothing pointing to it.
- Give the route its own `tango.MaxBodySize`, above the file's `MaxSize`.

[`examples/uploads`](../../examples/uploads) has a complete form with a file, and [`examples/board`](../../examples/board) two without.

## What it does not do

It has no lists of sub-forms, no rules across fields and no custom rules in tags; check those in the View. It does not derive a form from a model, or write a whole form.

`time.Time` is read and written as RFC 3339, which the browser's `datetime-local` does not send: use a text, or `model.Date`.

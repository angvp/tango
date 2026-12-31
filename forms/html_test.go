package forms_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/forms"
	"github.com/angvp/tango/model"
	"github.com/angvp/tango/storage"
	"github.com/angvp/tango/storagetest"
)

func ptr[T any](v T) *T { return &v }

func TestControlsFollowTheField(t *testing.T) {
	day, _ := model.ParseDate("2026-12-30")
	form := everythingForm.New(everything{
		Name: `"><script>`, Quantity: 1, Ratio: 0.25, Day: day, Size: "m", Colors: []string{"red", "blue"}, Terms: ptr(true),
	})
	for field, want := range map[string]string{
		"name":     `<input id="f-name" name="name" type="text" value="&#34;&gt;&lt;script&gt;" minlength="2" maxlength="10" required>`,
		"email":    `<input id="f-email" name="email" type="email" value="">`,
		"quantity": `<input id="f-quantity" name="quantity" type="number" value="1" min="1" max="9">`,
		"stock":    `<input id="f-stock" name="stock" type="number" value="" min="1">`,
		"price":    `<input id="f-price" name="price" type="number" value="0" step="any">`,
		"ratio":    `<input id="f-ratio" name="ratio" type="number" value="0.25" step="any" max="1.5">`,
		"day":      `<input id="f-day" name="day" type="date" value="2026-12-30">`,
		"news":     `<input id="f-news" name="news" type="checkbox" value="true">`,
		"terms":    `<input id="f-terms" name="terms" type="checkbox" value="true" checked required>`,
		"size": `<select id="f-size" name="size"><option value=""></option><option value="s">s</option>` +
			`<option value="m" selected>m</option><option value="l">l</option></select>`,
		"colors": `<select id="f-colors" name="colors" multiple><option value="red" selected>red</option>` +
			`<option value="green">green</option><option value="blue" selected>blue</option></select>`,
	} {
		if got := string(form.Input(field)); got != want {
			t.Errorf("%s:\n got %s\nwant %s", field, got, want)
		}
	}
}

func TestControlsFromATemplate(t *testing.T) {
	form := read(t, everythingForm, url.Values{"name": {"<b>\r\nx"}, "password": {"secret"}, "size": {"m"}})
	for text, want := range map[string]string{
		`{{.Input "email" "class" "a \"b\"" "autofocus" true "disabled" false "hx-get" "/x?a=1&b=2"}}`: `<input id="f-email" name="email" aria-invalid="true" aria-describedby="f-email-err" type="email" value="" class="a &#34;b&#34;" autofocus hx-get="/x?a=1&amp;b=2">`,
		`{{.Input "email" "id" "mail" "aria-describedby" "hint" "aria-invalid" "false"}}`:              `<input id="mail" name="email" aria-invalid="true" aria-describedby="hint mail-err" type="email" value="">`,
		`{{.Input "password" "type" "password" "maxlength" 72}}`:                                       `<input id="f-password" name="password" type="password" maxlength="72">`,
		`{{.Input "size" "type" "hidden"}}`:                                                            `<input id="f-size" name="size" type="hidden" value="m">`,
		`{{.Input "news" "type" "hidden"}}`:                                                            `<input id="f-news" name="news" type="hidden" value="">`,
		`{{.Input "quantity" "type" "range"}}`:                                                         `<input id="f-quantity" name="quantity" aria-invalid="true" aria-describedby="f-quantity-err" type="range" value="" min="1" max="9">`,
		`{{.Textarea "name" "rows" 5}}`:                                                                "<textarea id=\"f-name\" name=\"name\" minlength=\"2\" maxlength=\"10\" required rows=\"5\">\n&lt;b&gt;\r\nx</textarea>",
		`{{with .Error "email"}}<p>{{.}}</p>{{end}}{{with .Error "name"}}no{{end}}`:                    `<p>Enter an email address.</p>`,
	} {
		if got, err := execute(t, text, form); err != nil || got != want {
			t.Errorf("%s: %v\n got %s\nwant %s", text, err, got, want)
		}
	}
}

func TestAMistakeInATemplateIsItsError(t *testing.T) {
	form := everythingForm.New(everything{})
	for text, want := range map[string]string{
		`{{.Input "emial"}}`:                         "no field",
		`{{.Error "emial"}}`:                         "no field",
		`{{.Input "email" "class"}}`:                 "pairs",
		`{{.Input "email" "a b" "x"}}`:               "not an attribute name",
		`{{.Input "email" "class" "a" "CLASS" "b"}}`: "given twice",
		`{{.Input "email" "value" "x"}}`:             "the form writes",
		`{{.Input "email" "ONCLICK" "x"}}`:           "inline",
		`{{.Input "email" "type" "radio"}}`:          "cannot be an input of type",
		`{{.Input "colors" "type" "text"}}`:          "cannot be an input of type",
		`{{.Textarea "news"}}`:                       "cannot be a textarea",
	} {
		if _, err := execute(t, text, form); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want one with %q", text, err, want)
		}
	}
}

func TestSetOptions(t *testing.T) {
	type book struct {
		Genre  int64  `form:"genre"`
		Author *int64 `form:"author" check:"required"`
	}
	d := forms.Define[book]()
	genres := []forms.Choice{{Value: int64(1), Label: "Novel"}, {Value: 2, Label: "Essays & <more>"}}
	form := d.New(book{Genre: 2, Author: ptr(int64(1))})
	form.SetOptions("genre", genres)
	form.SetOptions("author", genres)
	if got, want := string(form.Input("genre")), `<select id="f-genre" name="genre"><option value=""></option><option value="1">Novel</option><option value="2" selected>Essays &amp; &lt;more&gt;</option></select>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := string(form.Input("author")); strings.Contains(got, `value=""`) || !strings.Contains(got, `value="1" selected`) {
		t.Errorf("a required choice that is made has no empty option: %s", got)
	}

	form = read(t, d, url.Values{"genre": {"9"}})
	form.SetOptions("genre", append([]forms.Choice{{Value: "", Label: "Choose"}}, genres...))
	form.SetOptions("author", genres)
	if got := string(form.Input("genre")); strings.Contains(got, "selected") || strings.Count(got, `value=""`) != 1 {
		t.Errorf("a value that is no option: %s", got)
	}
	if got := string(form.Input("author")); !strings.Contains(got, `<option value=""></option>`) {
		t.Errorf("a required choice not made yet needs an empty option: %s", got)
	}
	mustPanic(t, "no field", func() { form.SetOptions("gender", nil) })
}

func TestAFileControl(t *testing.T) {
	d := profileForm(storagetest.NewMemory())
	form := d.New(profile{Logo: &storage.UploadedFile{Filename: "x"}})
	if got, want := string(form.Input("logo", "accept", "image/*")), `<input id="f-logo" name="logo" type="file" required accept="image/*">`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	mustPanic(t, "cannot be an input", func() { form.Input("logo", "type", "text") })
}

func TestTextOfEachKind(t *testing.T) {
	type kinds struct {
		At   time.Time `form:"at"`
		N    *int      `form:"n"`
		List []int     `form:"list"`
		F    float32   `form:"f"`
	}
	form := forms.Define[kinds]().New(kinds{List: []int{1, 2}, F: 0.1})
	for field, want := range map[string]string{"at": "", "n": "", "list": "1, 2", "f": "0.1"} {
		if got := form.Text(field); got != want {
			t.Errorf("%s: %q, want %q", field, got, want)
		}
	}
	form.Values.At = time.Date(2026, 1, 31, 15, 4, 5, 0, time.UTC)
	if got := form.Text("at"); got != "2026-01-31T15:04:05Z" {
		t.Errorf("at: %q", got)
	}
}

package adminregistry

import (
	"context"
	"html/template"
	"reflect"
	"strings"
)

// SelectOption is one <option> in a foreign key field's <select>.
type SelectOption struct {
	Value    string
	Text     string
	Selected bool
}

// FieldContext carries what a Widget needs to render and parse one model
// field's create/edit form control. The same FieldContext is passed to both
// Render and Parse, so a widget can derive its own submitted form key(s)
// from Name identically on both sides — e.g. a multi-input widget might use
// Name+"_date" and Name+"_time" — rather than a render-time and parse-time
// convention drifting apart.
type FieldContext struct {
	// Name is the model field's Go name — also the base name a simple
	// widget reads directly from the submitted form, and the stable prefix
	// a multi-input widget derives its own input names from.
	Name string
	// Label is the field's display label (from Options.Labels, or a
	// humanized default).
	Label string
	// HelpText is optional descriptive text for the field (from
	// Options.HelpText); empty if unset.
	HelpText string
	// Value is the field's current value, formatted for display. Empty for
	// a new (zero) instance.
	Value string
	// MaxLength is the field's declared maximum length in characters (a
	// tango:"varchar=n" string), or 0 when the field is unbounded. The
	// built-in input renders it as the maxlength attribute; the server stays
	// the authority, since browsers count in UTF-16 units.
	MaxLength int
	// Checked is the field's current boolean value, for checkbox-shaped
	// widgets.
	Checked bool
	// ReadOnly reports whether the field should render non-editably and
	// ignore submitted form data entirely (Options.ReadOnly). A Widget set
	// via Options.Widgets is never consulted for a ReadOnly field — the
	// admin package renders a single generic read-only presentation
	// instead, uniformly, regardless of which Widget the field would
	// otherwise use.
	ReadOnly bool
	// SelectOptions lists every row of the related model as a value/label
	// pair, populated only for a foreign key field whose related model is
	// registered — nil otherwise.
	SelectOptions []SelectOption
	// RelatedCreateURL links to the related model's admin create page for
	// foreign-key fields whose related model is also admin-registered.
	// Empty means no quick-create affordance should render.
	RelatedCreateURL string
	// PreviewURL is the absolute admin URL a preview widget posts its text
	// to; empty for a widget that is not a PreviewWidget.
	PreviewURL string
	// RelatedCreateLabel is the accessible label for RelatedCreateURL.
	// Empty means widgets may fall back to their own default.
	RelatedCreateLabel string
	// RelatedLabel is the display label of the row a lookup field currently
	// points at, or empty when the field is unset or the row has no label
	// other than its key.
	RelatedLabel string
	// LookupURL is the absolute admin URL a lookup widget searches the
	// related model at; empty for a widget that is not a lookup.
	LookupURL string
	// Required reports whether the field is declared notnull. A lookup then
	// offers no way to clear it.
	Required bool
	// FileURL is where the field's current file is served, for a file widget
	// that has the host's URL for it; empty when there is none.
	FileURL string
	// Error is the message the form shows beside this field after a failed
	// save, or empty when the field has no error. The built-in widgets mark
	// their control aria-invalid when it is set; a custom widget may do the
	// same.
	Error string
}

// DescribedBy returns the value for the control's aria-describedby: the ids
// of the field's help text and error element, in that order, separated by a
// space. It is empty when the field has neither.
func (f FieldContext) DescribedBy() string {
	var ids []string
	if f.HelpText != "" {
		ids = append(ids, "field-"+f.Name+"-help")
	}
	if f.Error != "" {
		ids = append(ids, "field-"+f.Name+"-error")
	}
	return strings.Join(ids, " ")
}

// FieldValues is the whole submitted form, so a Widget's Parse can read
// more than one input for a single Go field (see FieldContext.Name).
type FieldValues interface {
	Get(key string) string
	Has(key string) bool
}

// Widget renders one model field's create/edit form control and parses its
// submitted value back into the Go field, replacing tanGO's default
// behavior for that field alone — nothing else about the form changes.
// ctx is the request's context: a widget translates its own messages with
// i18n.T(ctx, key, fallback), so a host catalog can word them.
// tanGO's built-in field behaviors (a generic text/number/date-time input,
// a checkbox, a textarea, and the foreign-key select) are themselves
// Widgets, set via Options.Widgets like any custom one.
//
// This interface, the built-in widgets other than JSON and Markdown, and
// Options' Widgets/Labels/HelpText/ReadOnly/FieldOrder fields are
// best-effort, not a stable contract; see docs/compatibility.md. A widget's
// Render output may include its own <link>/<script> tags for CSS/JS
// (served via its owning app's own embed.FS route, per the convention
// reusable apps already use for static assets); since there is no shared
// deduplication, that output must be idempotent — safe to emit once per
// rendered instance — because the same widget on multiple fields will
// render its tags more than once.
type Widget interface {
	Render(ctx context.Context, f FieldContext) template.HTML
	Parse(ctx context.Context, f FieldContext, form FieldValues, dest reflect.Value) error
}

// PreviewWidget is the optional extension a Widget implements when its field
// can show a preview of the submitted text. Only the Markdown widget uses it
// today. Admin owns the preview route: it calls Preview for the one derived,
// staff-only endpoint of a preview field and wraps the result, so a widget
// cannot register a route. Preview receives a context derived from the
// request's and must not persist anything; the caller applies the deadline and output limits.
type PreviewWidget interface {
	Preview(ctx context.Context, source string) (template.HTML, error)
}

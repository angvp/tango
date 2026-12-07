package admin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/adminregistry"
	"github.com/angvp/tango/model"
)

const dateTimeLayout = "2006-01-02T15:04"

// humanizeFieldName splits a Go field name's words apart for display, e.g.
// "CreatedAt" -> "Created At", "UserID" -> "User ID". Consecutive uppercase
// letters (acronyms) are kept together.
func humanizeFieldName(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			switch {
			case unicode.IsLower(prev) || unicode.IsDigit(prev):
				b.WriteByte(' ')
			case unicode.IsUpper(prev) && i+1 < len(runes) && unicode.IsLower(runes[i+1]):
				b.WriteByte(' ')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// dateType is the Go type of model.Date. Date and time.Time are both structs,
// so the admin chooses a widget by this type, never by reflect.Kind alone.
var dateType = reflect.TypeFor[model.Date]()

// setDateFromString parses raw into a model.Date field. An empty value is the
// zero date. Anything other than an exact YYYY-MM-DD is a dateParseError, so
// the form shows the Date message rather than the datetime one.
func setDateFromString(fieldValue reflect.Value, raw string) error {
	if raw == "" {
		fieldValue.Set(reflect.ValueOf(model.Date{}))
		return nil
	}
	date, err := model.ParseDate(raw)
	if err != nil {
		return dateParseError{err: err}
	}
	fieldValue.Set(reflect.ValueOf(date))
	return nil
}

// decimalType is the Go type of model.Decimal, shown as a text input because
// a number input would round-trip the value through a float in the browser.
var decimalType = reflect.TypeFor[model.Decimal]()

// errBlankDecimal is a cleared amount. It is refused rather than saved as
// zero, so a money field never changes to 0 because a box was left empty.
var errBlankDecimal = errors.New("admin: blank decimal")

// setDecimalFromString parses raw into a model.Decimal field. Anything but a
// plain decimal number, an empty value included, is a decimalParseError.
func setDecimalFromString(fieldValue reflect.Value, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return decimalParseError{err: errBlankDecimal}
	}
	d, err := model.ParseDecimal(raw)
	if err != nil {
		return decimalParseError{err: err}
	}
	fieldValue.Set(reflect.ValueOf(d))
	return nil
}

// inputTypeForKind returns the HTML input type for a supported Go kind.
func inputTypeForKind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "checkbox"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Struct:
		if t == dateType {
			return "date"
		}
		if t == decimalType {
			return "text"
		}
		return "datetime-local"
	default:
		return "text"
	}
}

// orderedEditableFields returns meta's non-primary-key fields, ordered per
// opts.FieldOrder (fields not listed there keep their default order,
// appended after the ordered ones).
func orderedEditableFields(meta model.ModelMeta, fieldOrder []string) []model.FieldMeta {
	byName := make(map[string]model.FieldMeta, len(meta.Fields))
	var editable []model.FieldMeta
	for _, field := range meta.Fields {
		if field.PrimaryKey {
			continue
		}
		byName[field.Name] = field
		editable = append(editable, field)
	}

	if len(fieldOrder) == 0 {
		return editable
	}

	placed := make(map[string]bool, len(fieldOrder))
	ordered := make([]model.FieldMeta, 0, len(editable))
	for _, name := range fieldOrder {
		if field, ok := byName[name]; ok {
			ordered = append(ordered, field)
			placed[name] = true
		}
	}
	for _, field := range editable {
		if !placed[field.Name] {
			ordered = append(ordered, field)
		}
	}
	return ordered
}

func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// buildFieldContext builds the FieldContext for one field — label, help
// text, read-only flag, current value/checked state, and (for a foreign
// key field) the related model's select options — from field metadata,
// admin.Options, and instance (the value to pre-fill from: the existing
// stored row on edit, or the zero reflect.Value on create). This is the
// single source of FieldContext for both rendering (buildFormFields) and
// parsing (populateFromForm), so a Widget's Render and Parse always see
// the same FieldContext, so a widget derives its form keys from Name on both sides.
//
// The second return value reports whether a foreign key field's related
// model resolved to a registered model at all (always true for a
// non-foreign-key field) — used only to decide whether to fall back to a
// plain numeric input when it didn't; it does not distinguish that from a
// registered-but-empty related table, which still gets a real (empty)
// select.
type formContextOptions struct {
	CurrentURL     string
	PreselectField string
	PreselectValue string
	// FieldErrors maps a field's Go name to the message shown beside it.
	FieldErrors map[string]string
	// Submitted is the form a refused save was sent with. When set, each
	// editable field shows what was typed rather than the stored value.
	Submitted FieldValues
	// Files are the model's file fields, for the link to a current file.
	Files *fileFields
}

func buildFieldContext(ctx context.Context, store *db.Store, models *model.Registry, adminReg *adminregistry.Registry, field model.FieldMeta, opts adminregistry.Options, instance reflect.Value, formOpts formContextOptions) (FieldContext, bool) {
	fc := FieldContext{
		Name:      field.Name,
		Label:     humanizeFieldName(field.Name),
		MaxLength: field.MaxLength,
		ReadOnly:  contains(opts.ReadOnly, field.Name),
		Required:  field.NotNull,
	}
	if label, ok := opts.Labels[field.Name]; ok {
		fc.Label = label
	}
	if helpText, ok := opts.HelpText[field.Name]; ok {
		fc.HelpText = helpText
	}
	fc.Error = formOpts.FieldErrors[field.Name]

	if instance.IsValid() {
		fieldValue := instance.FieldByName(field.Name)
		fc.Value = formatFieldValue(fieldValue)
		if field.Type.Kind() == reflect.Bool {
			fc.Checked = fieldValue.Bool()
		}
	}
	if formOpts.Submitted != nil && !fc.ReadOnly {
		if field.Type.Kind() == reflect.Bool {
			fc.Checked = formOpts.Submitted.Has(field.Name)
		} else if formOpts.Submitted.Has(field.Name) {
			fc.Value = formOpts.Submitted.Get(field.Name)
		}
	}
	if formOpts.PreselectField == field.Name {
		fc.Value = formOpts.PreselectValue
	}

	if field.ForeignKey == "" {
		return fc, true
	}

	if opts.Labels[field.Name] == "" {
		fc.Label = capitalizeFirst(humanizeFieldName(field.ForeignKey))
	}
	ok := true
	if _, isLookup := opts.Widgets[field.Name].(LookupWidget); isLookup {
		// A lookup never lists its target: it reads the one row the field
		// points at, so the form costs one read however large the target is.
		fc = withLookupCurrentRow(ctx, store, models, adminReg, field.ForeignKey, fc)
	} else {
		var options []SelectOption
		options, ok = relatedSelectOptions(ctx, store, models, adminReg, field, fc.Value)
		fc.SelectOptions = options
	}
	if registration, adminRegistered := adminReg.Get(field.ForeignKey); adminRegistered && formOpts.CurrentURL != "" {
		fc.RelatedCreateURL = relatedCreateURL(field.ForeignKey, adminReg, formOpts.CurrentURL, field.Name)
		fc.RelatedCreateLabel = i18n.T(ctx, "admin.fk.add_new", "Add new %s", targetNoun(adminReg, field.ForeignKey, registration.Model))
	}
	return fc, ok
}

func relatedCreateURL(targetName string, adminReg *adminregistry.Registry, currentURL string, fieldName string) string {
	registration, ok := adminReg.Get(targetName)
	if !ok {
		return ""
	}
	next := appendQuery(currentURL, adminPreselectFieldParam, fieldName)
	values := url.Values{}
	values.Set("next", next)
	values.Set(adminPreselectFieldParam, fieldName)
	return "/admin/" + db.ColumnName(registration.Model.Name) + "/new/?" + values.Encode()
}

// widgetForField picks field's effective Widget: the generic read-only
// presentation if it's read-only (regardless of any Options.Widgets
// override), else that override if set, else a plain numeric input if
// it's a foreign key field whose related model didn't resolve
// (fkResolved false), else tanGO's built-in default for its Go kind.
func widgetForField(field model.FieldMeta, opts adminregistry.Options, fc FieldContext, fkResolved bool) Widget {
	switch {
	case fc.ReadOnly:
		return readOnlyWidget{}
	case opts.Widgets[field.Name] != nil:
		return opts.Widgets[field.Name]
	case field.ForeignKey != "" && !fkResolved:
		return inputWidget{InputType: inputTypeForKind(field.Type)}
	default:
		return defaultWidgetForField(field)
	}
}

// buildFormFields builds the rendered form field descriptors for a model,
// optionally pre-filled from an existing instance (zero Value if instance
// is the zero reflect.Value). Each field is rendered by its Widget, backed
// by store/models/adminReg for foreign-key fields — pass
// nil for all three from a caller that never registers foreign keys.
func buildFormFields(ctx context.Context, store *db.Store, models *model.Registry, adminReg *adminregistry.Registry, meta model.ModelMeta, opts adminregistry.Options, instance reflect.Value, formOpts formContextOptions) []formField {
	var fields []formField

	for _, field := range orderedEditableFields(meta, opts.FieldOrder) {
		if hiddenUntilStored(field, instance) {
			continue
		}
		fc, fkResolved := buildFieldContext(ctx, store, models, adminReg, field, opts, instance, formOpts)
		widget := widgetForField(field, opts, fc, fkResolved)
		if _, ok := widget.(PreviewWidget); ok {
			fc.PreviewURL = previewPath(meta.Name, field.Name)
		}
		if _, ok := widget.(LookupWidget); ok {
			fc.LookupURL = lookupPath(meta.Name, field.Name)
		}
		if _, ok := widget.(FileWidget); ok {
			fc.FileURL = formOpts.Files.linkFor(field.Name, fc.Value)
		}
		// A built-in widget prints its help text under its label; any other
		// widget leaves it to the form, which prints it beneath the control.
		markup := widget.Render(ctx, fc)
		helpText := fc.HelpText
		if printsHelp(markup, field.Name) {
			helpText = ""
		}
		fields = append(fields, formField{Name: field.Name, Label: fc.Label, HTML: markup, HelpText: helpText, Error: fc.Error, AddHref: fc.RelatedCreateURL, AddLabel: fc.RelatedCreateLabel})
	}

	return fields
}

// hiddenUntilStored reports whether the form leaves out field: one of the
// created, updated or deleted fields that holds no value yet, which is every
// field of a row being created. They show, read-only, once the row has them.
func hiddenUntilStored(field model.FieldMeta, instance reflect.Value) bool {
	if !(field.Created || field.Updated || field.Deleted) {
		return false
	}
	return !instance.IsValid() || instance.FieldByName(field.Name).IsZero()
}

func formatFieldValue(v reflect.Value) string {
	if d, ok := v.Interface().(model.Date); ok {
		return d.String()
	}
	if d, ok := v.Interface().(model.Decimal); ok {
		return d.String()
	}
	if t, ok := v.Interface().(time.Time); ok {
		if t.IsZero() {
			return ""
		}
		return t.Format(dateTimeLayout)
	}
	return fmt.Sprint(v.Interface())
}

// missingRequiredValue reports whether a notnull field holds a value the
// store writes as NULL: an unset foreign key, time or date. Saving it would be
// refused by the database, so the form refuses it first. An empty string,
// false and zero are ordinary values of their columns.
func missingRequiredValue(field model.FieldMeta, value reflect.Value) bool {
	if field.PrimaryKey || !field.NotNull || !value.IsZero() {
		return false
	}
	return field.ForeignKey != "" || field.Type == reflect.TypeFor[time.Time]() || field.Type == dateType
}

// populateFromForm parses form values into dest's editable fields (skipping
// the primary key) via each field's Widget, returning an error naming the
// first field that fails to parse. A field listed in opts.ReadOnly is never
// parsed from form data: existing holds the row's current values (a valid
// reflect.Value on edit, or the zero reflect.Value on create), and a
// read-only field is copied from there instead — on create, that leaves it
// at its Go zero value, since existing is invalid. Every other field's
// Widget.Parse receives the same FieldContext buildFormFields would have
// rendered it with (built from existing, so an edit's Parse sees the row's
// current values, the values the form was rendered from), not a bare field name.
func populateFromForm(ctx context.Context, store *db.Store, models *model.Registry, adminReg *adminregistry.Registry, dest reflect.Value, meta model.ModelMeta, opts adminregistry.Options, form FieldValues, existing reflect.Value) error {
	var fieldErrors map[string]string
	for _, field := range meta.Fields {
		if field.PrimaryKey {
			continue
		}

		fieldValue := dest.FieldByName(field.Name)

		if contains(opts.ReadOnly, field.Name) {
			if existing.IsValid() {
				fieldValue.Set(existing.FieldByName(field.Name))
			}
			continue
		}

		fc, fkResolved := buildFieldContext(ctx, store, models, adminReg, field, opts, existing, formContextOptions{})
		widget := widgetForField(field, opts, fc, fkResolved)

		if err := widget.Parse(ctx, fc, form, fieldValue); err != nil {
			if fieldErrors == nil {
				fieldErrors = map[string]string{}
			}
			fieldErrors[field.Name] = parseErrorMessage(ctx, fc, err)
		}
	}

	for _, field := range meta.Fields {
		if _, refused := fieldErrors[field.Name]; refused || !missingRequiredValue(field, dest.FieldByName(field.Name)) {
			continue
		}
		if fieldErrors == nil {
			fieldErrors = map[string]string{}
		}
		fieldErrors[field.Name] = i18n.T(ctx, "admin.error.required", "This field is required.")
	}

	if fieldErrors != nil {
		return &formFieldErrors{messages: fieldErrors}
	}
	return nil
}

func setFieldFromString(fieldValue reflect.Value, fieldType reflect.Type, raw string, present bool) error {
	switch fieldType.Kind() {
	case reflect.String:
		fieldValue.SetString(raw)
	case reflect.Bool:
		fieldValue.SetBool(present)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if raw == "" {
			fieldValue.SetInt(0)
			return nil
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return valueParseError{kind: fieldType.Kind(), err: err}
		}
		fieldValue.SetInt(v)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if raw == "" {
			fieldValue.SetUint(0)
			return nil
		}
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return valueParseError{kind: fieldType.Kind(), err: err}
		}
		fieldValue.SetUint(v)
	case reflect.Float32, reflect.Float64:
		if raw == "" {
			fieldValue.SetFloat(0)
			return nil
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return valueParseError{kind: fieldType.Kind(), err: err}
		}
		fieldValue.SetFloat(v)
	case reflect.Struct:
		if fieldType == dateType {
			return setDateFromString(fieldValue, raw)
		}
		if fieldType == decimalType {
			return setDecimalFromString(fieldValue, raw)
		}
		if raw == "" {
			fieldValue.Set(reflect.ValueOf(time.Time{}))
			return nil
		}
		v, err := time.Parse(dateTimeLayout, raw)
		if err != nil {
			return valueParseError{kind: fieldType.Kind(), err: err}
		}
		fieldValue.Set(reflect.ValueOf(v))
	default:
		return fmt.Errorf("unsupported field kind %s", fieldType.Kind())
	}

	return nil
}

// parsePKValue parses raw (from a URL path segment) into a value typed to
// match the primary key field's Go kind.
func parsePKValue(field model.FieldMeta, raw string) (any, error) {
	switch field.Type.Kind() {
	case reflect.String:
		return raw, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, err
		}
		return v, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return nil, err
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unsupported primary key kind %s", field.Type.Kind())
	}
}

// setPKField sets fieldValue (the destination struct's primary key field)
// from raw, matching its Go kind.
func setPKField(fieldValue reflect.Value, field model.FieldMeta, raw string) error {
	value, err := parsePKValue(field, raw)
	if err != nil {
		return err
	}

	switch v := value.(type) {
	case string:
		fieldValue.SetString(v)
	case int64:
		fieldValue.SetInt(v)
	case uint64:
		fieldValue.SetUint(v)
	}

	return nil
}

func primaryKeyField(meta model.ModelMeta) (model.FieldMeta, error) {
	for _, field := range meta.Fields {
		if field.PrimaryKey {
			return field, nil
		}
	}
	return model.FieldMeta{}, fmt.Errorf("model %s has no primary key field", meta.Name)
}

// storeFailure turns a refusal from Store.Create or Store.Update into what
// the form shows: messages beside the fields it names, or one form-level
// message. It reports false for any other error, which stays a server error.
// The messages never include the submitted value or the database's text.
func storeFailure(ctx context.Context, err error, meta model.ModelMeta, opts adminregistry.Options) (fieldErrors map[string]string, formError string, refused bool) {
	if messages, ok := tooLongFieldErrors(ctx, err, opts); ok {
		return messages, "", true
	}
	if messages, ok := invalidJSONFieldErrors(ctx, err); ok {
		return messages, "", true
	}
	if db.IsUniqueConstraintViolation(err) {
		if field, ok := uniqueViolationField(meta, err); ok {
			return map[string]string{field.Name: uniqueFieldMessage(ctx, meta, field, opts)}, "", true
		}
		return nil, i18n.T(ctx, "admin.error.unique_form", "Another %s already uses one of these values.", displayNoun(meta, opts)), true
	}
	if errors.Is(err, db.ErrInvalidForeignKey) || isForeignKeyViolation(err) {
		return nil, i18n.T(ctx, "admin.error.foreign_key", "The item you chose no longer exists. Choose another and save again."), true
	}
	return nil, "", false
}

// tooLongFieldErrors turns a db.ValueTooLongError into the message shown
// beside the offending field, using the field's label.
func tooLongFieldErrors(ctx context.Context, err error, opts adminregistry.Options) (map[string]string, bool) {
	var tooLong *db.ValueTooLongError
	if !errors.As(err, &tooLong) {
		return nil, false
	}
	message := i18n.T(ctx, "admin.error.max_length", "Use at most %d characters. You entered %d.", tooLong.Max, tooLong.Got)
	return map[string]string{tooLong.Field: message}, true
}

// invalidJSONFieldErrors turns a db.InvalidJSONError from Store.Create or
// Store.Update into a fixed message beside the field. The decoder's own
// error text is deliberately not shown: it can quote the document.
func invalidJSONFieldErrors(ctx context.Context, err error) (map[string]string, bool) {
	var invalid *db.InvalidJSONError
	if !errors.As(err, &invalid) {
		return nil, false
	}
	message := i18n.T(ctx, "admin.error.invalid_json", notValidJSON)
	return map[string]string{invalid.Field: message}, true
}

package forms

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/internal/input"
)

// Messages are the texts of a form's errors, by rule ("required") or by field
// and rule ("name.required"). The most specific one is used. A rule with no
// text here takes the one the i18n catalog of the request's locale has under
// "forms." and the rule's name, and then the English one.
//
// The rules are required, min and max (a number), min_length and max_length (a
// text), min_items and max_items (a list), oneof, email, invalid (a value that
// is not of the field's type), file_too_large and file_type. In the text of a
// rule with a limit, %s is that limit.
type Messages map[string]string

const (
	ruleFileTooLarge = "file_too_large"
	ruleFileType     = "file_type"
)

var english = map[string]string{
	input.RuleRequired:  "This field is required.",
	input.RuleMin:       "Must be %s or more.",
	input.RuleMax:       "Must be %s or less.",
	input.RuleMinLength: "Must have %s or more characters.",
	input.RuleMaxLength: "Must have %s or fewer characters.",
	input.RuleMinItems:  "Choose %s or more.",
	input.RuleMaxItems:  "Choose %s or fewer.",
	input.RuleOneOf:     "Choose one of the options.",
	input.RuleEmail:     "Enter an email address.",
	input.RuleInvalid:   "Enter a valid value.",
	ruleFileTooLarge:    "The file is too large. The limit is %s.",
	ruleFileType:        "This kind of file is not accepted.",
}

func (d *definition) checkMessages() error {
	for key, text := range d.messages {
		field, rule, forField := strings.Cut(key, ".")
		if !forField {
			rule = key
		} else if d.field(field) == nil {
			return fmt.Errorf("the message %q names no field of the form", key)
		}
		fallback, known := english[rule]
		if !known {
			rules := make([]string, 0, len(english))
			for name := range english {
				rules = append(rules, name)
			}
			slices.Sort(rules)
			return fmt.Errorf("the message %q names no rule; they are %s", key, strings.Join(rules, ", "))
		}
		if strings.Contains(text, "%s") && !strings.Contains(fallback, "%s") {
			return fmt.Errorf("the message %q has a %%s, and %s has no limit", key, rule)
		}
	}
	return nil
}

func (d *definition) message(ctx context.Context, field, rule, limit string) string {
	text, ok := d.messages[field+"."+rule]
	if !ok {
		text, ok = d.messages[rule]
	}
	if !ok {
		text = i18n.T(ctx, "forms."+rule, english[rule])
	}
	return strings.ReplaceAll(text, "%s", limit)
}

// size writes a limit in bytes for a person.
func size(bytes int64) string {
	for _, unit := range []struct {
		name  string
		bytes int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}} {
		if bytes >= unit.bytes {
			whole := strconv.FormatFloat(float64(bytes)/float64(unit.bytes), 'f', 1, 64)
			return strings.TrimSuffix(whole, ".0") + " " + unit.name
		}
	}
	return strconv.FormatInt(bytes, 10) + " bytes"
}

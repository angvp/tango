package i18n

import (
	"context"
	"strings"
)

// N returns the translation of key for a count n, choosing between two inline
// English forms: one for a count of exactly one, other for every other count.
// It looks up key+".one" or key+".other" in the catalog, so a catalog holds
// both forms under their own keys, and passes args to the chosen string as T
// does (usually n itself).
//
//	i18n.N(ctx, "cart.tickets", n, "%d ticket", "%d tickets", n)
//
// The form follows the locale's language: "one" is exactly 1 for most
// languages, 0 or 1 for French and Portuguese, and no count for Chinese,
// Japanese, Korean, Vietnamese, Thai and Indonesian, which have a single
// "other" form. A language with more forms (Russian, Polish, Arabic) is not
// covered: it gets the English rule. Use T with your own keys for those.
// A missing form falls back to the inline text and is reported like any
// missing key.
func N(ctx context.Context, key string, n int, one, other string, args ...any) string {
	form := PluralForm(Locale(ctx), n)
	fallback := other
	if form == "one" {
		fallback = one
	}
	return T(ctx, key+"."+form, fallback, args...)
}

// PluralForm names the form, "one" or "other", that locale uses for n.
func PluralForm(locale string, n int) string {
	if n < 0 {
		n = -n
	}
	switch strings.ToLower(baseLanguage(locale)) {
	case "zh", "ja", "ko", "vi", "th", "id", "ms":
		return "other"
	case "fr", "pt":
		if n == 0 || n == 1 {
			return "one"
		}
		return "other"
	}
	if n == 1 {
		return "one"
	}
	return "other"
}

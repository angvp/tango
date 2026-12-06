package i18n_test

import (
	"context"
	"testing"

	"github.com/angvp/tango/i18n"
	"github.com/angvp/tango/i18n/i18ntest"
)

func TestNPicksTheFormByCountAndLocale(t *testing.T) {
	i18ntest.Isolate(t)
	i18n.RegisterCatalog("es", map[string]string{"cart.tickets.one": "%d entrada", "cart.tickets.other": "%d entradas"})
	i18n.RegisterCatalog("fr", map[string]string{"cart.tickets.one": "%d billet", "cart.tickets.other": "%d billets"})
	i18n.RegisterCatalog("ja", map[string]string{"cart.tickets.other": "%d 枚"})

	cases := []struct {
		locale string
		n      int
		want   string
	}{
		{"es", 0, "0 entradas"}, {"es", 1, "1 entrada"}, {"es", 2, "2 entradas"}, {"es-MX", 1, "1 entrada"},
		{"fr", 0, "0 billet"}, {"fr", 1, "1 billet"}, {"fr", 2, "2 billets"},
		{"ja", 1, "1 枚"}, {"ja", 5, "5 枚"},
		{"", 1, "1 ticket"}, {"", 3, "3 tickets"}, {"de", 1, "1 ticket"}, {"es", -1, "-1 entrada"},
	}
	for _, c := range cases {
		ctx := i18n.WithLocale(context.Background(), c.locale)
		got := i18n.N(ctx, "cart.tickets", c.n, "%d ticket", "%d tickets", c.n)
		if got != c.want {
			t.Errorf("N(%q, %d) = %q, want %q", c.locale, c.n, got, c.want)
		}
	}
}

func TestNFallsBackToTheInlineFormWhenTheCatalogLacksIt(t *testing.T) {
	i18ntest.Isolate(t)
	i18n.RegisterCatalog("es", map[string]string{"cart.tickets.other": "%d entradas"})
	ctx := i18n.WithLocale(context.Background(), "es")
	if got := i18n.N(ctx, "cart.tickets", 1, "%d ticket", "%d tickets", 1); got != "1 ticket" {
		t.Errorf("got %q, want the inline English one form", got)
	}
}

func TestNReportsAMissingPluralForm(t *testing.T) {
	i18ntest.Isolate(t)
	i18n.RegisterCatalog("es", map[string]string{"other.key": "x"})
	var seen []string
	i18n.OnMissing(func(locale, key string) { seen = append(seen, locale+":"+key) })
	i18n.N(i18n.WithLocale(context.Background(), "es"), "cart.tickets", 2, "%d ticket", "%d tickets", 2)
	if len(seen) != 1 || seen[0] != "es:cart.tickets.other" {
		t.Errorf("missing = %v, want the plural key reported", seen)
	}
}

func TestPluralFormNamesTheForm(t *testing.T) {
	for _, c := range []struct {
		locale string
		n      int
		want   string
	}{{"en", 1, "one"}, {"en", 0, "other"}, {"fr-CA", 0, "one"}, {"pt", 0, "one"}, {"pt", 2, "other"}, {"zh-Hans", 1, "other"}, {"ko", 1, "other"}} {
		if got := i18n.PluralForm(c.locale, c.n); got != c.want {
			t.Errorf("PluralForm(%q, %d) = %q, want %q", c.locale, c.n, got, c.want)
		}
	}
}

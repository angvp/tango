package admin

import (
	"testing"

	"github.com/angvp/tango"
)

// TestPageLinksFromPaginate covers the changelist's conversion of
// tango.Paginate's window: no links for a single page, and numbers, the
// current page and ellipsis markers carried over. The window's shape is
// tango.Paginate's own, tested there.
func TestPageLinksFromPaginate(t *testing.T) {
	t.Run("produces no links for a single page or none", func(t *testing.T) {
		for _, total := range []int{0, 1, pageSize} {
			if links := pageLinks(tango.Paginate(1, pageSize, total)); links != nil {
				t.Fatalf("total %d: links = %+v, want nil", total, links)
			}
		}
	})

	t.Run("carries numbers, the current page and ellipses over", func(t *testing.T) {
		paged := tango.Paginate(10, pageSize, pageSize*20)
		links := pageLinks(paged)
		if len(links) != len(paged.Links) {
			t.Fatalf("got %d links, want %d", len(links), len(paged.Links))
		}
		ellipses, current := 0, 0
		for i, link := range links {
			source := paged.Links[i]
			if link.Number != source.Number || link.Current != source.Current || link.Ellipsis != source.Ellipsis {
				t.Fatalf("links[%d] = %+v, want %+v", i, link, source)
			}
			if link.Ellipsis {
				ellipses++
			}
			if link.Current {
				current++
				if link.Number != 10 {
					t.Fatalf("current link = %+v, want page 10", link)
				}
			}
		}
		if ellipses != 2 || current != 1 {
			t.Fatalf("ellipses = %d, current = %d, want 2 and 1", ellipses, current)
		}
	})
}

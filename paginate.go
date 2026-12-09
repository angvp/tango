package tango

import "fmt"

const pageWindowSiblings = 2

// PageLink is one entry in a Page's compact page-number window.
type PageLink struct {
	Number   int
	Current  bool
	Ellipsis bool
}

// Page holds the clamped pagination state and SQL Offset/Limit for a public list.
type Page struct {
	Page       int
	PerPage    int
	Total      int
	TotalPages int
	Offset     int
	Limit      int
	HasPrev    bool
	HasNext    bool
	PrevPage   int
	NextPage   int
	Links      []PageLink
}

// Paginate computes clamped pagination metadata for page, perPage, and total
// rows without running any database queries. perPage must be positive;
// Paginate panics otherwise, so a perPage that comes from the request must be
// validated or clamped first.
func Paginate(page, perPage, total int) Page {
	if perPage <= 0 {
		panic(fmt.Sprintf("tango: Paginate needs a positive perPage, got %d", perPage))
	}
	if total < 0 {
		total = 0
	}
	totalPages := max(1, (total+perPage-1)/perPage)
	if page < 1 {
		page = 1
	} else if page > totalPages {
		page = totalPages
	}
	hasPrev := page > 1
	prevPage := 0
	if hasPrev {
		prevPage = page - 1
	}
	hasNext := page < totalPages
	nextPage := 0
	if hasNext {
		nextPage = page + 1
	}
	return Page{
		Page:       page,
		PerPage:    perPage,
		Total:      total,
		TotalPages: totalPages,
		Offset:     (page - 1) * perPage,
		Limit:      perPage,
		HasPrev:    hasPrev,
		HasNext:    hasNext,
		PrevPage:   prevPage,
		NextPage:   nextPage,
		Links:      buildPageLinks(page, totalPages),
	}
}

func buildPageLinks(current, totalPages int) []PageLink {
	if totalPages <= 1 {
		return []PageLink{{Number: 1, Current: true}}
	}
	winStart := max(2, current-pageWindowSiblings)
	winEnd := min(totalPages-1, current+pageWindowSiblings)

	links := []PageLink{{Number: 1, Current: current == 1}}
	if winStart > 2 {
		if winStart == 3 {
			links = append(links, PageLink{Number: 2, Current: current == 2})
		} else {
			links = append(links, PageLink{Ellipsis: true})
		}
	}
	for n := winStart; n <= winEnd; n++ {
		links = append(links, PageLink{Number: n, Current: n == current})
	}
	if winEnd < totalPages-1 {
		if winEnd == totalPages-2 {
			links = append(links, PageLink{Number: totalPages - 1, Current: current == totalPages-1})
		} else {
			links = append(links, PageLink{Ellipsis: true})
		}
	}
	links = append(links, PageLink{Number: totalPages, Current: current == totalPages})
	return links
}

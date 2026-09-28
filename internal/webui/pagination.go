package webui

import "strconv"

// PerPageOptions are the page sizes the list pages offer, in the order the
// dropdown shows them. It is an allowlist rather than a free integer because it
// arrives from the query string: an arbitrary value would let anyone ask for
// ?per_page=1000000 and make the gateway render every probe on every request.
var PerPageOptions = []int{10, 25, 50, 100}

// DefaultPerPage is used when the request names no size, or names one that is
// not in PerPageOptions.
const DefaultPerPage = 25

// pagerWindow is how many page numbers are shown on each side of the current
// one before the run is elided.
const pagerWindow = 2

// Pagination is one page of a list, plus everything a template needs to draw the
// controls around it.
//
// Numbers is precomputed here rather than derived in the template because the
// template func map (webui.funcs) has no arithmetic: a template cannot count to
// TotalPages, so it must be handed the numbers to print.
type Pagination struct {
	Page       int
	PerPage    int
	Total      int
	TotalPages int
	// Numbers holds the page numbers to render, in order. A zero is not a page:
	// it marks an elided run, which the template draws as an ellipsis.
	Numbers []int
	HasPrev bool
	HasNext bool
	// PrevPage and NextPage are what a link should point at. They are computed
	// here because the template func map has no arithmetic, so `{{.Page | add 1}}`
	// is not available to a template.
	PrevPage int
	NextPage int
	// From and To are the 1-based inclusive range of rows on this page, for a
	// "第 X–Y 条，共 N 条" caption. Both are zero when the list is empty.
	From int
	To   int
}

// Pager is a Pagination plus the page's own query string, which every pager link
// has to carry: without it, turning a page would silently drop the operator's
// filter or reset the page size they chose.
//
// The string is built by the caller because only it knows which filters its page
// has. It must already end in "?" or "&", so a link is Query + "page=N". Every
// value inside it comes from a closed set — a known filter name, an allowlisted
// size — which is why it needs no escaping.
type Pager struct {
	Pagination
	Query string
}

// NewPagination clamps its inputs into a page that exists.
//
// page and perPage come straight from the query string, so neither can be
// trusted: a page past the end would otherwise render an empty table with no way
// back, and a page of zero or less would produce a negative offset. Both are
// rounded to something real instead of being rejected, which is the same
// treatment the probe list already gives an unrecognised ?filter= value.
func NewPagination(total, perPage, page int) Pagination {
	if perPage <= 0 {
		perPage = DefaultPerPage
	}

	totalPages := (total + perPage - 1) / perPage
	if totalPages < 1 {
		// An empty list still has one page. Otherwise the caption would read
		// "第 1 页 / 共 0 页" and a reload would have nowhere to land.
		totalPages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}

	p := Pagination{
		Page:       page,
		PerPage:    perPage,
		Total:      total,
		TotalPages: totalPages,
		Numbers:    pageNumbers(page, totalPages),
		HasPrev:    page > 1,
		HasNext:    page < totalPages,
		PrevPage:   page - 1,
		NextPage:   page + 1,
	}
	if total > 0 {
		p.From = (page-1)*perPage + 1
		p.To = page * perPage
		if p.To > total {
			p.To = total
		}
	}
	return p
}

// Bounds returns the half-open range of rows on this page, so a caller can slice
// without repeating the empty-list guard: From and To are both zero when there
// are no rows, and From-1 would be -1.
func (p Pagination) Bounds() (int, int) {
	if p.Total == 0 {
		return 0, 0
	}
	return p.From - 1, p.To
}

// pageNumbers returns the numbers to draw, eliding a long run with zeroes.
//
// Without the elision a deployment with 500 probes at 10 per page would print
// fifty links in a row and push the table off the screen.
func pageNumbers(page, totalPages int) []int {
	if totalPages <= pagerWindow*2+3 {
		out := make([]int, totalPages)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}

	out := []int{1}
	lo, hi := page-pagerWindow, page+pagerWindow
	if lo < 2 {
		lo = 2
	}
	if hi > totalPages-1 {
		hi = totalPages - 1
	}
	// Widen the run rather than leaving a gap of one, which would cost more
	// width than the number it replaces.
	if lo == 3 {
		lo = 2
	}
	if hi == totalPages-2 {
		hi = totalPages - 1
	}
	if lo > 2 {
		out = append(out, 0)
	}
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	if hi < totalPages-1 {
		out = append(out, 0)
	}
	return append(out, totalPages)
}

// PerPageFromQuery reads a per-page size, falling back to DefaultPerPage for
// anything not in PerPageOptions.
func PerPageFromQuery(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return DefaultPerPage
	}
	for _, ok := range PerPageOptions {
		if n == ok {
			return n
		}
	}
	return DefaultPerPage
}

// PageFromQuery reads a 1-based page number. Anything unparseable becomes page
// one; NewPagination does the range clamp, because only it knows the total.
func PageFromQuery(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

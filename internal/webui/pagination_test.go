package webui

import (
	"reflect"
	"testing"
)

func TestNewPaginationClampsWhatTheQueryStringCanSay(t *testing.T) {
	cases := []struct {
		name               string
		total, perPage, in int
		wantPage           int
		wantTotalPages     int
		wantFrom, wantTo   int
		wantPrev, wantNext bool
	}{
		{"empty list still has one page", 0, 25, 1, 1, 1, 0, 0, false, false},
		{"first page", 70, 25, 1, 1, 3, 1, 25, false, true},
		{"middle page", 70, 25, 2, 2, 3, 26, 50, true, true},
		{"last page is short", 70, 25, 3, 3, 3, 51, 70, true, false},
		{"past the end lands on the last page", 70, 25, 99, 3, 3, 51, 70, true, false},
		{"zero lands on the first page", 70, 25, 0, 1, 3, 1, 25, false, true},
		{"negative lands on the first page", 70, 25, -4, 1, 3, 1, 25, false, true},
		{"exact multiple has no empty trailing page", 50, 25, 3, 2, 2, 26, 50, true, false},
		{"a bad per-page falls back to the default", 70, 0, 1, 1, 3, 1, 25, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NewPagination(tc.total, tc.perPage, tc.in)
			if got.Page != tc.wantPage || got.TotalPages != tc.wantTotalPages {
				t.Errorf("page %d/%d, want %d/%d", got.Page, got.TotalPages, tc.wantPage, tc.wantTotalPages)
			}
			if got.From != tc.wantFrom || got.To != tc.wantTo {
				t.Errorf("rows %d–%d, want %d–%d", got.From, got.To, tc.wantFrom, tc.wantTo)
			}
			if got.HasPrev != tc.wantPrev || got.HasNext != tc.wantNext {
				t.Errorf("prev/next %v/%v, want %v/%v", got.HasPrev, got.HasNext, tc.wantPrev, tc.wantNext)
			}
		})
	}
}

// A run of page numbers is elided with a zero, which the template draws as an
// ellipsis. Without this, 500 probes at 10 per page would print fifty links.
func TestPaginationElidesLongRuns(t *testing.T) {
	cases := []struct {
		page, totalPages int
		want             []int
	}{
		{1, 3, []int{1, 2, 3}},
		{1, 7, []int{1, 2, 3, 4, 5, 6, 7}},
		{1, 20, []int{1, 2, 3, 0, 20}},
		{2, 20, []int{1, 2, 3, 4, 0, 20}},
		{10, 20, []int{1, 0, 8, 9, 10, 11, 12, 0, 20}},
		{19, 20, []int{1, 0, 17, 18, 19, 20}},
		{20, 20, []int{1, 0, 18, 19, 20}},
	}
	for _, tc := range cases {
		if got := pageNumbers(tc.page, tc.totalPages); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("pageNumbers(%d, %d) = %v, want %v", tc.page, tc.totalPages, got, tc.want)
		}
	}
}

func TestPerPageAndPageFromQuery(t *testing.T) {
	perPage := map[string]int{
		"": DefaultPerPage, "25": 25, "10": 10, "100": 100,
		// Not in the allowlist: an unbounded value would let a request render
		// every probe at once.
		"26": DefaultPerPage, "1000000": DefaultPerPage, "abc": DefaultPerPage, "-5": DefaultPerPage,
	}
	for raw, want := range perPage {
		if got := PerPageFromQuery(raw); got != want {
			t.Errorf("PerPageFromQuery(%q) = %d, want %d", raw, got, want)
		}
	}

	page := map[string]int{"": 1, "3": 3, "0": 1, "-2": 1, "abc": 1}
	for raw, want := range page {
		if got := PageFromQuery(raw); got != want {
			t.Errorf("PageFromQuery(%q) = %d, want %d", raw, got, want)
		}
	}
}

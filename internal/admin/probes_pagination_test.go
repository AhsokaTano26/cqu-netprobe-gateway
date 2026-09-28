package admin

import (
	"fmt"
	"strings"
	"testing"
)

// seedProbesForAdmin makes n probes whose IDs sort in creation order, so a page
// can be identified by which IDs it does and does not contain. ListProbes orders
// by probe_id, so the numbering is what decides the pages.
func seedProbesForAdmin(t *testing.T, h *adminHarness, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("hx-sy%02d-aaaaaa", i)
		seedProbeForAdmin(t, h, id, "hash-"+id)
	}
}

func TestProbeListPaginates(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)
	seedProbesForAdmin(t, h, 30)

	first := h.get(t, "/admin", cookie).Body.String()
	if !strings.Contains(first, "hx-sy01-aaaaaa") {
		t.Error("page one is missing its first probe")
	}
	if strings.Contains(first, "hx-sy30-aaaaaa") {
		t.Error("page one contains a probe that belongs on page two")
	}
	if !strings.Contains(first, "第 1–25 条，共 30 条") {
		t.Errorf("the caption does not describe page one:\n%s", first)
	}

	second := h.get(t, "/admin?page=2", cookie).Body.String()
	if !strings.Contains(second, "hx-sy30-aaaaaa") {
		t.Error("page two is missing the last probe")
	}
	if strings.Contains(second, "hx-sy01-aaaaaa") {
		t.Error("page two repeats page one")
	}
	if !strings.Contains(second, "第 26–30 条，共 30 条") {
		t.Errorf("the caption does not describe page two:\n%s", second)
	}

	// A page past the end is clamped rather than rendering an empty table, which
	// would read as "there are no probes".
	past := h.get(t, "/admin?page=99", cookie).Body.String()
	if !strings.Contains(past, "hx-sy30-aaaaaa") {
		t.Error("a page past the end did not land on the last page")
	}

	small := h.get(t, "/admin?per_page=10", cookie).Body.String()
	if strings.Contains(small, "hx-sy11-aaaaaa") {
		t.Error("per_page=10 rendered more than ten rows")
	}
	if !strings.Contains(small, "hx-sy10-aaaaaa") {
		t.Error("per_page=10 rendered fewer than ten rows")
	}

	// 9999 is not in the allowlist. Taking it literally would render every probe
	// on every request, which is the reason the allowlist exists.
	bogus := h.get(t, "/admin?per_page=9999", cookie).Body.String()
	if !strings.Contains(bogus, "第 1–25 条，共 30 条") {
		t.Error("an unlisted per_page did not fall back to the default")
	}
}

// Turning a page must not change what is being listed. The pager links carry the
// filter and the page size for exactly this reason.
func TestProbeListPagerLinksKeepFilterAndPageSize(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)
	seedProbesForAdmin(t, h, 30)

	body := h.get(t, "/admin?filter=all&per_page=10", cookie).Body.String()
	if !strings.Contains(body, "/admin?filter=all&amp;per_page=10&amp;page=2") {
		t.Errorf("the pager link dropped the filter or the page size:\n%s", body)
	}

	// The filter links reset to page one but keep the size, so switching tabs
	// does not resize the page under the operator.
	//
	// Note the bare "&" here and the "&amp;" above: the filter links are literal
	// template text, which html/template does not escape, while the pager link
	// interpolates .Query and therefore does. Both are valid HTML and resolve to
	// the same URL.
	if !strings.Contains(body, "/admin?filter=online&per_page=10") {
		t.Errorf("a filter link dropped the page size:\n%s", body)
	}
}

// The size picker has to be offered on the page, not just accepted from the URL.
func TestProbeListOffersAPageSizePicker(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)

	body := h.get(t, "/admin", cookie).Body.String()
	if !strings.Contains(body, `name="per_page"`) {
		t.Error("the page does not offer a page-size picker")
	}
	for _, size := range []string{">10<", ">25<", ">50<", ">100<"} {
		if !strings.Contains(body, size) {
			t.Errorf("the picker does not offer size %s", size)
		}
	}
}

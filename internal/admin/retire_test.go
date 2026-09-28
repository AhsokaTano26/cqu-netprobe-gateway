package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRetireWindowSaveAndValidation(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)
	csrf := csrfFrom(t, h.get(t, "/admin/settings", cookie).Body.String())

	// The card has to say what the sweep does to disabled probes: an operator who
	// bulk-creates probes and disables the ones not yet installed would otherwise
	// lose them without warning.
	page := h.get(t, "/admin/settings", cookie).Body.String()
	if !strings.Contains(page, "已被禁用的探针同样会被删除") {
		t.Error("the settings page does not warn that disabled probes are eligible")
	}

	// A window shorter than the floor is refused rather than clamped: silently
	// rounding up would leave the operator believing they had set a day.
	rec := h.post(t, "/admin/settings/retire", url.Values{"csrf": {csrf}, "retire_hours": {"1"}}, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a one-hour window = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "不能短于") {
		t.Errorf("the rejection does not explain the floor: %s", rec.Body.String())
	}

	if rec := h.post(t, "/admin/settings/retire", url.Values{"csrf": {csrf}, "retire_hours": {"720"}}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("a valid window = %d, want 303; body = %s", rec.Code, rec.Body.String())
	}
	if hours, err := h.store.ProbeRetireTTLHours(); err != nil {
		t.Fatalf("ProbeRetireTTLHours() error = %v", err)
	} else if hours != 720 {
		t.Errorf("stored window = %d hours, want 720", hours)
	}

	// And zero turns it off, which is how the feature is disabled again.
	if rec := h.post(t, "/admin/settings/retire", url.Values{"csrf": {csrf}, "retire_hours": {"0"}}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("zero = %d, want 303", rec.Code)
	}
	if hours, _ := h.store.ProbeRetireTTLHours(); hours != 0 {
		t.Errorf("after zero the window is %d hours", hours)
	}
}

func TestRetireWindowSaveRequiresCSRF(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)

	rec := h.post(t, "/admin/settings/retire", url.Values{"retire_hours": {"720"}}, cookie)
	if rec.Code != http.StatusForbidden {
		t.Errorf("CSRF-less save = %d, want 403", rec.Code)
	}
}

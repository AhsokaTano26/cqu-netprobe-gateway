package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/tano/cqu-netprobe-gateway/internal/store"
)

// The label is presentation only. This test pins both halves of that: what the
// page shows moves, and what reaches the database — and therefore the
// network_type Prometheus label — does not.
func TestProbeListShowsTheConfiguredNetworkLabel(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)
	seedProbeForAdmin(t, h, "hx-sy01-aaaaaa", "hash-a")

	body := h.get(t, "/admin", cookie).Body.String()
	if !strings.Contains(body, "有线网") {
		t.Error("the probe list does not show the built-in network label")
	}
	if strings.Contains(body, ">wired<") {
		t.Error("the probe list shows the raw enum value instead of a label")
	}

	csrf := csrfFrom(t, h.get(t, "/admin/settings", cookie).Body.String())
	rec := h.post(t, "/admin/settings/network-labels",
		url.Values{"csrf": {csrf}, "wired_label": {"网线"}, "wireless_label": {"WiFi"}}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save status = %d, want 303; body = %s", rec.Code, rec.Body.String())
	}

	if body = h.get(t, "/admin", cookie).Body.String(); !strings.Contains(body, "网线") {
		t.Error("the probe list did not pick up the saved label")
	}

	p, err := h.store.GetProbe("hx-sy01-aaaaaa")
	if err != nil {
		t.Fatalf("GetProbe() error = %v", err)
	}
	if p.NetworkType != "wired" {
		t.Errorf("NetworkType = %q; the stored value must stay the raw enum value", p.NetworkType)
	}
}

func TestNetworkLabelSaveRejectsAnEmptyName(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)
	csrf := csrfFrom(t, h.get(t, "/admin/settings", cookie).Body.String())

	rec := h.post(t, "/admin/settings/network-labels",
		url.Values{"csrf": {csrf}, "wired_label": {"  "}, "wireless_label": {"无线网"}}, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	// The message is rendered next to the field, so it has to name it.
	if !strings.Contains(rec.Body.String(), "wired") {
		t.Errorf("the message does not say which type was rejected: %s", rec.Body.String())
	}
	// The typed values come back rather than being replaced by the stored ones.
	if !strings.Contains(rec.Body.String(), `value="无线网"`) {
		t.Error("a rejected submission did not hand the form back as typed")
	}
}

func TestNetworkLabelSaveRequiresCSRF(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)

	rec := h.post(t, "/admin/settings/network-labels",
		url.Values{"wired_label": {"网线"}, "wireless_label": {"WiFi"}}, cookie)
	if rec.Code != http.StatusForbidden {
		t.Errorf("CSRF-less save = %d, want 403", rec.Code)
	}
}

// The registration form offers the same enum, so it shows the same labels.
func TestRegistrationFormShowsTheConfiguredNetworkLabel(t *testing.T) {
	h := newAdminHarness(t, "test-password-value")
	cookie := h.login(t)

	// The registration page renders an empty-catalogue notice instead of the form
	// when there is nothing to select, so the catalogue has to exist for the
	// network picker to be on the page at all.
	if err := h.store.CreateCampus(&store.Campus{Code: "hx", Name: "虎溪"}); err != nil {
		t.Fatalf("CreateCampus() error = %v", err)
	}
	if err := h.store.CreateBuilding(&store.Building{Code: "sy01", CampusCode: "hx",
		BuildingGroupCode: "sy", BuildingGroupName: "松园", Name: "松园一栋"}); err != nil {
		t.Fatalf("CreateBuilding() error = %v", err)
	}

	csrf := csrfFrom(t, h.get(t, "/admin/settings", cookie).Body.String())
	if rec := h.post(t, "/admin/settings/network-labels",
		url.Values{"csrf": {csrf}, "wired_label": {"网线"}, "wireless_label": {"WiFi"}}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("save status = %d", rec.Code)
	}

	body := h.get(t, "/?campus=hx", nil).Body.String()
	if !strings.Contains(body, "网线") || !strings.Contains(body, "WiFi") {
		t.Error("the registration form does not show the configured labels")
	}
	// The values that reach the database stay the enum.
	if !strings.Contains(body, `value="wired"`) || !strings.Contains(body, `value="wireless"`) {
		t.Error("the registration form no longer submits the raw enum values")
	}
}

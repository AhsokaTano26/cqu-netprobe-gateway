package portal

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tano/cqu-netprobe-gateway/internal/store"
)

// seedPublicProbe creates a probe; a non-zero lastSeen also marks it as having
// reported, which is what puts it in the public catalogue.
func seedPublicProbe(t *testing.T, h *harness, probeID, networkType string, lastSeen time.Time) {
	t.Helper()
	err := h.store.CreateProbe(&store.Probe{
		ProbeID: probeID, TokenHash: "hash-" + probeID,
		CampusCode: "hx", CampusName: "虎溪",
		BuildingGroupCode: "sy", BuildingGroupName: "松园",
		BuildingCode: "sy01", BuildingName: "松园一栋",
		NetworkType: networkType, Enabled: true, CreatedVia: "public",
		Description: "宿舍探针",
	})
	if err != nil {
		t.Fatalf("CreateProbe(%s) error = %v", probeID, err)
	}
	if !lastSeen.IsZero() {
		if err := h.store.MarkProbeSeen(probeID, lastSeen); err != nil {
			t.Fatalf("MarkProbeSeen(%s) error = %v", probeID, err)
		}
	}
}

// The page is public: no session, no cookie, no CSRF.
func TestPublicProbeListNeedsNoSession(t *testing.T) {
	h := newHarness(t)
	if rec := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 for an anonymous request", rec.Code)
	}
}

func TestPublicProbeListShowsTheDeployment(t *testing.T) {
	h := newHarness(t)
	seedPublicProbe(t, h, "hx-sy01-aaaaaa", "wired", h.clock.Add(-time.Minute))

	body := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	for _, want := range []string{"hx-sy01-aaaaaa", "虎溪", "松园", "松园一栋", "有线网"} {
		if !strings.Contains(body, want) {
			t.Errorf("the public list does not show %q", want)
		}
	}
}

// A probe that was created and never installed has never been part of the
// deployment, so it is not part of the public catalogue either.
func TestPublicProbeListHidesProbesThatNeverReported(t *testing.T) {
	h := newHarness(t)
	seedPublicProbe(t, h, "hx-sy01-never", "wired", time.Time{})
	seedPublicProbe(t, h, "hx-sy02-seen", "wired", h.clock.Add(-time.Minute))

	body := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	if strings.Contains(body, "hx-sy01-never") {
		t.Error("a probe that has never reported is on the public list")
	}
	if !strings.Contains(body, "hx-sy02-seen") {
		t.Error("a probe that has reported is missing from the public list")
	}
}

func TestPublicProbeListOnlineBadge(t *testing.T) {
	h := newHarness(t)
	seedPublicProbe(t, h, "hx-sy01-recent", "wired", h.clock.Add(-5*time.Second))
	seedPublicProbe(t, h, "hx-sy02-stale", "wired", h.clock.Add(-10*time.Minute))

	body := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	if strings.Count(body, "在线") < 1 || !strings.Contains(body, "离线") {
		t.Errorf("the badge does not distinguish the two states:\n%s", body)
	}
	// The recent one is inside the threshold, the stale one is not; both reported,
	// so both are listed.
	for _, id := range []string{"hx-sy01-recent", "hx-sy02-stale"} {
		if !strings.Contains(body, id) {
			t.Errorf("%s is missing from the list", id)
		}
	}
}

func TestPublicProbeListUsesTheConfiguredNetworkLabel(t *testing.T) {
	h := newHarness(t)
	seedPublicProbe(t, h, "hx-sy01-aaaaaa", "wireless", h.clock.Add(-time.Minute))

	if err := h.store.SetNetworkTypeLabels(map[string]string{"wired": "网线", "wireless": "WiFi"}); err != nil {
		t.Fatalf("SetNetworkTypeLabels() error = %v", err)
	}

	body := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	if !strings.Contains(body, "WiFi") {
		t.Error("the public list does not use the configured label")
	}
	// And the stored value is untouched.
	p, err := h.store.GetProbe("hx-sy01-aaaaaa")
	if err != nil {
		t.Fatalf("GetProbe() error = %v", err)
	}
	if p.NetworkType != "wireless" {
		t.Errorf("NetworkType = %q, want the raw enum value", p.NetworkType)
	}
}

func TestPublicProbeListPaginates(t *testing.T) {
	h := newHarness(t)
	for i := 1; i <= 30; i++ {
		seedPublicProbe(t, h, fmt.Sprintf("hx-sy%02d-aaaaaa", i), "wired", h.clock.Add(-time.Minute))
	}

	first := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	if !strings.Contains(first, "hx-sy01-aaaaaa") || strings.Contains(first, "hx-sy30-aaaaaa") {
		t.Error("page one does not hold exactly the first page of probes")
	}
	if !strings.Contains(first, "第 1–25 条，共 30 条") {
		t.Errorf("the caption does not describe page one:\n%s", first)
	}

	second := h.do(t, http.MethodGet, "/probes?page=2", nil, "10.1.2.3:5555").Body.String()
	if !strings.Contains(second, "hx-sy30-aaaaaa") || strings.Contains(second, "hx-sy01-aaaaaa") {
		t.Error("page two does not hold the remainder")
	}

	small := h.do(t, http.MethodGet, "/probes?per_page=10", nil, "10.1.2.3:5555").Body.String()
	if strings.Contains(small, "hx-sy11-aaaaaa") {
		t.Error("per_page=10 rendered more than ten rows")
	}
	// The pager has to carry the size, or turning a page silently resets it.
	if !strings.Contains(small, "/probes?per_page=10&amp;page=2") {
		t.Errorf("the pager link dropped the page size:\n%s", small)
	}
}

// The page is anonymous. Nothing that identifies the deployment beyond the probe
// ID belongs on it.
func TestPublicProbeListLeaksNothingInternal(t *testing.T) {
	h := newHarness(t)
	seedPublicProbe(t, h, "hx-sy01-aaaaaa", "wired", h.clock.Add(-time.Minute))

	body := h.do(t, http.MethodGet, "/probes", nil, "10.1.2.3:5555").Body.String()
	for _, banned := range []string{"hash-", "created_via", "Token", "token", "probe_version"} {
		if strings.Contains(body, banned) {
			t.Errorf("the public list contains %q", banned)
		}
	}
}

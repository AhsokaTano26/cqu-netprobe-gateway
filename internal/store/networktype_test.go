package store

import (
	"strings"
	"testing"
)

func TestNetworkTypeLabelsDefaultWhenUnset(t *testing.T) {
	s := newTestStore(t)

	labels, custom, err := s.NetworkTypeLabels()
	if err != nil {
		t.Fatalf("NetworkTypeLabels() error = %v", err)
	}
	if custom {
		t.Error("a fresh store reports a custom set")
	}
	for _, key := range NetworkTypes {
		if labels[key] == "" {
			t.Errorf("%s has no default display name", key)
		}
	}
}

func TestNetworkTypeLabelsRoundTrip(t *testing.T) {
	s := newTestStore(t)

	want := map[string]string{"wired": "网线", "wireless": "WiFi"}
	if err := s.SetNetworkTypeLabels(want); err != nil {
		t.Fatalf("SetNetworkTypeLabels() error = %v", err)
	}

	got, custom, err := s.NetworkTypeLabels()
	if err != nil {
		t.Fatalf("NetworkTypeLabels() error = %v", err)
	}
	if !custom {
		t.Error("a saved set is not reported as custom")
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// The two defaults must not be reachable for mutation through the accessor: a
// page that wrote to the map it was handed would corrupt every later caller.
func TestNetworkTypeLabelsHandsOutCopies(t *testing.T) {
	s := newTestStore(t)

	first, _, err := s.NetworkTypeLabels()
	if err != nil {
		t.Fatalf("NetworkTypeLabels() error = %v", err)
	}
	first["wired"] = "tampered"

	second, _, err := s.NetworkTypeLabels()
	if err != nil {
		t.Fatalf("NetworkTypeLabels() error = %v", err)
	}
	if second["wired"] == "tampered" {
		t.Error("mutating the returned map changed what the next caller sees")
	}
}

func TestValidateNetworkTypeLabels(t *testing.T) {
	cases := map[string]map[string]string{
		"a missing type":      {"wired": "有线网"},
		"an extra key":        {"wired": "有线网", "wireless": "无线网", "satellite": "卫星"},
		"an empty name":       {"wired": "", "wireless": "无线网"},
		"a whitespace name":   {"wired": "   ", "wireless": "无线网"},
		"an overlong name":    {"wired": strings.Repeat("长", maxNetworkTypeLabelLen+1), "wireless": "无线网"},
		"a renamed key":       {"cable": "有线网", "wireless": "无线网"},
		"an entirely empty s": {},
	}
	for name, labels := range cases {
		if err := ValidateNetworkTypeLabels(labels); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	// The messages are shown verbatim on the settings form, so they have to name
	// what is wrong in the language the rest of that page uses.
	err := ValidateNetworkTypeLabels(map[string]string{"wired": "", "wireless": "无线网"})
	if err == nil || !strings.Contains(err.Error(), "wired") {
		t.Errorf("the empty-name error does not say which type: %v", err)
	}
}

func TestSetNetworkTypeLabelsRejectsAnInvalidSet(t *testing.T) {
	s := newTestStore(t)

	if err := s.SetNetworkTypeLabels(map[string]string{"wired": "有线网"}); err == nil {
		t.Fatal("an incomplete set was stored")
	}
	// And nothing was written, so the defaults are still in force.
	if _, custom, _ := s.NetworkTypeLabels(); custom {
		t.Error("a rejected set reached the settings table")
	}
}

// A row that no longer parses falls back to the defaults rather than erroring:
// only the settings page writes it, and it validates first, so this takes a
// manual database edit — not a reason to fail every page that shows a label.
func TestNetworkTypeLabelsFallsBackOnACorruptRow(t *testing.T) {
	s := newTestStore(t)

	if err := s.SetSetting(networkTypeLabelsKey, "{not json"); err != nil {
		t.Fatalf("SetSetting() error = %v", err)
	}
	labels, custom, err := s.NetworkTypeLabels()
	if err != nil {
		t.Fatalf("NetworkTypeLabels() error = %v", err)
	}
	if custom {
		t.Error("a corrupt row is reported as custom")
	}
	if labels["wired"] == "" {
		t.Error("a corrupt row did not fall back to the defaults")
	}
}

package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// networkTypeLabelsKey is the settings row holding the display names for the
// network_type values. Absent means the defaults below.
const networkTypeLabelsKey = "network_type_labels"

// NetworkTypes are the values network_type may hold, in display order.
//
// The set is closed and not configurable. network_type is a Prometheus identity
// label (internal/metrics/names.go), so a new value is a new series and a typo
// is a permanent extra one — which is why internal/admin and internal/portal
// both validate against exactly these two. What an administrator can change is
// how they are *shown*; what reaches the database and the label cannot move.
var NetworkTypes = []string{"wired", "wireless"}

// defaultNetworkTypeLabels are the display names used until an administrator
// saves their own.
var defaultNetworkTypeLabels = map[string]string{"wired": "有线网", "wireless": "无线网"}

// DefaultNetworkTypeLabels returns a fresh copy of the built-in display names,
// so a caller that writes to what it was given cannot corrupt the default every
// later caller would then receive.
func DefaultNetworkTypeLabels() map[string]string {
	return copyLabels(defaultNetworkTypeLabels)
}

// maxNetworkTypeLabelLen bounds a display name. It reaches an HTML attribute and
// a table cell, never a label value, so the limit is about layout rather than
// the wire format.
const maxNetworkTypeLabelLen = 32

// NetworkTypeLabels returns the display names for the network types.
//
// The bool reports whether an administrator has saved their own. A stored value
// that no longer parses or validates yields the defaults and custom=false rather
// than an error, following MeasurementConfig: only the settings page writes this
// row, and it validates first, so getting here takes a manual database edit —
// and failing the page over a cosmetic string would be out of proportion. Only a
// failed read is an error.
func (s *Store) NetworkTypeLabels() (map[string]string, bool, error) {
	raw, ok, err := s.Setting(networkTypeLabelsKey)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return DefaultNetworkTypeLabels(), false, nil
	}

	var labels map[string]string
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		return DefaultNetworkTypeLabels(), false, nil
	}
	if err := ValidateNetworkTypeLabels(labels); err != nil {
		return DefaultNetworkTypeLabels(), false, nil
	}
	return labels, true, nil
}

// SetNetworkTypeLabels stores display names. It validates before writing, so an
// unusable set cannot reach a page through the admin UI.
func (s *Store) SetNetworkTypeLabels(labels map[string]string) error {
	if err := ValidateNetworkTypeLabels(labels); err != nil {
		return fmt.Errorf("store: network type labels are not valid: %w", err)
	}
	encoded, err := json.Marshal(labels)
	if err != nil {
		return fmt.Errorf("store: encode network type labels: %w", err)
	}
	return s.SetSetting(networkTypeLabelsKey, string(encoded))
}

// ValidateNetworkTypeLabels rejects a set that would leave a network type
// unlabelled or would introduce a key the enum does not have.
//
// The messages are Chinese because the settings form shows them verbatim next to
// the field that was rejected.
func ValidateNetworkTypeLabels(labels map[string]string) error {
	if len(labels) != len(NetworkTypes) {
		return fmt.Errorf("必须且只能为 %s 各提供一个显示名", strings.Join(NetworkTypes, "、"))
	}
	for _, key := range NetworkTypes {
		name, ok := labels[key]
		if !ok {
			return fmt.Errorf("缺少 %s 的显示名", key)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("%s 的显示名不能为空", key)
		}
		if utf8.RuneCountInString(name) > maxNetworkTypeLabelLen {
			return fmt.Errorf("%s 的显示名不能超过 %d 个字符", key, maxNetworkTypeLabelLen)
		}
	}
	return nil
}

// copyLabels hands out a fresh map so a caller that mutates what it was given
// cannot corrupt the package-level defaults.
func copyLabels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

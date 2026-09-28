package store

import (
	"fmt"
	"strconv"
	"time"
)

// probeRetireTTLKey is the settings row holding how long a probe may sit without
// ever having had a push accepted. Absent or zero means the sweep is off, which
// is how every deployment starts: this is the only feature in the gateway that
// destroys rows on its own, so it has to be turned on deliberately.
const probeRetireTTLKey = "probe_retire_ttl"

// MinProbeRetireTTLHours is the shortest window the settings page accepts.
//
// A window shorter than a day is not a threshold, it is a mistake: the operator
// is about to bulk-create probes and install them over the following days, and
// every not-yet-installed probe would go on the first sweep. Setting that
// requires editing the settings table directly, which is a deliberate act in a
// way that typing "1" into a form is not.
const MinProbeRetireTTLHours = 24

// ProbeRetireTTLHours returns the configured window in hours, or zero when the
// sweep is off. A stored value that no longer parses is treated as off rather
// than as an error — the same treatment NetworkTypeLabels gives a corrupt row,
// and the safe direction for something that deletes.
func (s *Store) ProbeRetireTTLHours() (int, error) {
	raw, ok, err := s.Setting(probeRetireTTLKey)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours <= 0 {
		return 0, nil
	}
	return hours, nil
}

// SetProbeRetireTTLHours stores the window. Zero turns the sweep off.
func (s *Store) SetProbeRetireTTLHours(hours int) error {
	if hours != 0 && hours < MinProbeRetireTTLHours {
		return fmt.Errorf("自动删除期限不能短于 %d 小时", MinProbeRetireTTLHours)
	}
	return s.SetSetting(probeRetireTTLKey, strconv.Itoa(hours))
}

// MarkProbeSeen records that a push from this probe was accepted, which is what
// makes "has this probe ever reported?" answerable from the database.
//
// It is written on every accepted push rather than tracked in memory. An
// in-memory "already stamped" set would suppress its own retry: one failed write
// would leave a probe that is pushing every ten seconds looking like it had
// never reported, and the sweep would delete it. Reading the row and writing it
// every time costs one indexed UPDATE and cannot get out of step.
//
// A missing row is not an error. The probe may have been deleted between the
// authentication read and this write, and the caller is in the middle of
// answering a push it has already decided to accept.
func (s *Store) MarkProbeSeen(probeID string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE probes SET last_seen_at = ? WHERE probe_id = ?`,
		at.UTC().Unix(), probeID)
	if err != nil {
		return fmt.Errorf("store: mark probe seen: %w", err)
	}
	return nil
}

// UnseenProbesBefore returns the probes that have never had a push accepted and
// were created before cutoff.
//
// Disabled probes are included: an administrator disabling a probe does not make
// it installed, and the deployment pattern this exists for is creating a batch
// and enabling each one as it is fitted. The settings page says so.
func (s *Store) UnseenProbesBefore(cutoff time.Time) ([]Probe, error) {
	rows, err := s.db.Query(`SELECT `+probeColumns+` FROM probes
		WHERE last_seen_at IS NULL AND created_at < ? ORDER BY probe_id`, cutoff.UTC().Unix())
	if err != nil {
		return nil, fmt.Errorf("store: list unseen probes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []Probe{}
	for rows.Next() {
		p, err := scanProbe(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan unseen probe: %w", err)
		}
		out = append(out, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate unseen probes: %w", err)
	}
	return out, nil
}

// DeleteProbeIfUnseen deletes a probe only while it is still eligible, reporting
// whether it did.
//
// The eligibility test is repeated inside the DELETE on purpose. The sweep reads
// its candidates and then deletes them one by one; a probe that accepts a push
// in between would otherwise be deleted on the strength of a SELECT that is no
// longer true. With one connection the two statements cannot interleave, so
// either the UPDATE lands first and this matches nothing, or this lands first
// and the UPDATE matches nothing.
func (s *Store) DeleteProbeIfUnseen(probeID string, cutoff time.Time) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM probes
		WHERE probe_id = ? AND last_seen_at IS NULL AND created_at < ?`,
		probeID, cutoff.UTC().Unix())
	if err != nil {
		return false, fmt.Errorf("store: delete unseen probe: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: delete unseen probe: %w", err)
	}
	return n == 1, nil
}

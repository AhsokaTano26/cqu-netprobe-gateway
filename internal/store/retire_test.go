package store

import (
	"testing"
	"time"
)

// probeAged inserts a probe whose created_at is well in the past, so it is a
// candidate for the sweep as soon as it is old enough.
func probeAged(t *testing.T, s *Store, probeID string, created time.Time) {
	t.Helper()
	p := &Probe{
		ProbeID: probeID, TokenHash: "hash-" + probeID,
		CampusCode: "hx", CampusName: "虎溪",
		BuildingGroupCode: "sy", BuildingGroupName: "松园",
		BuildingCode: "sy01", BuildingName: "松园一栋",
		NetworkType: "wired", Enabled: true, CreatedVia: "admin",
		CreatedAt: created, UpdatedAt: created,
	}
	if err := s.CreateProbe(p); err != nil {
		t.Fatalf("CreateProbe(%s) error = %v", probeID, err)
	}
}

func TestTheWindowIsOffUntilItIsSet(t *testing.T) {
	s := newTestStore(t)

	hours, err := s.ProbeRetireTTLHours()
	if err != nil {
		t.Fatalf("ProbeRetireTTLHours() error = %v", err)
	}
	if hours != 0 {
		t.Errorf("a fresh store has a window of %d hours; the sweep must start off", hours)
	}

	// A window short enough to delete a batch on the first tick is refused
	// outright. The deployment pattern this guards is creating probes and
	// installing them over the following days.
	if err := s.SetProbeRetireTTLHours(1); err == nil {
		t.Error("a one-hour window was accepted")
	}
	if err := s.SetProbeRetireTTLHours(MinProbeRetireTTLHours); err != nil {
		t.Errorf("the minimum window was refused: %v", err)
	}
	if err := s.SetProbeRetireTTLHours(0); err != nil {
		t.Errorf("turning the sweep back off was refused: %v", err)
	}
	if hours, _ := s.ProbeRetireTTLHours(); hours != 0 {
		t.Errorf("after turning it off the window is %d hours", hours)
	}
}

func TestUnseenProbesAreTheOnesThatNeverReported(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)

	probeAged(t, s, "hx-sy01-never", old)
	probeAged(t, s, "hx-sy02-seen", old)
	probeAged(t, s, "hx-sy03-recent", time.Now().UTC().Add(-time.Hour))
	if err := s.MarkProbeSeen("hx-sy02-seen", time.Now().UTC()); err != nil {
		t.Fatalf("MarkProbeSeen() error = %v", err)
	}

	got, err := s.UnseenProbesBefore(cutoff)
	if err != nil {
		t.Fatalf("UnseenProbesBefore() error = %v", err)
	}
	if len(got) != 1 || got[0].ProbeID != "hx-sy01-never" {
		ids := make([]string, len(got))
		for i, p := range got {
			ids[i] = p.ProbeID
		}
		t.Fatalf("candidates = %v, want only the probe that never reported and is old enough", ids)
	}
}

// The candidate listing and the delete are separate statements, so the delete
// carries the eligibility test itself. A probe that pushed in between survives.
func TestDeleteProbeIfUnseenRefusesOnceTheProbeHasReported(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	probeAged(t, s, "hx-sy01-aaaaaa", old)

	// Listed as a candidate...
	if got, _ := s.UnseenProbesBefore(cutoff); len(got) != 1 {
		t.Fatalf("the probe was not listed as a candidate")
	}
	// ...and then it pushes.
	if err := s.MarkProbeSeen("hx-sy01-aaaaaa", time.Now().UTC()); err != nil {
		t.Fatalf("MarkProbeSeen() error = %v", err)
	}

	gone, err := s.DeleteProbeIfUnseen("hx-sy01-aaaaaa", cutoff)
	if err != nil {
		t.Fatalf("DeleteProbeIfUnseen() error = %v", err)
	}
	if gone {
		t.Fatal("a probe that reported between the listing and the delete was deleted")
	}
	if _, err := s.GetProbe("hx-sy01-aaaaaa"); err != nil {
		t.Errorf("the probe is gone: %v", err)
	}
}

func TestDeleteProbeIfUnseenRemovesAProbeThatNeverReported(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	probeAged(t, s, "hx-sy01-aaaaaa", old)

	gone, err := s.DeleteProbeIfUnseen("hx-sy01-aaaaaa", cutoff)
	if err != nil {
		t.Fatalf("DeleteProbeIfUnseen() error = %v", err)
	}
	if !gone {
		t.Fatal("the probe was not deleted")
	}
	if _, err := s.GetProbe("hx-sy01-aaaaaa"); err == nil {
		t.Error("the probe is still there")
	}
}

// The backfill is what stands between an upgrade and deleting the fleet: every
// row that exists when migration 003 runs has to end up non-NULL, whatever its
// created_at says, so no pre-existing probe can be read as "never reported".
//
// This exercises the statement rather than the runner — the runner has no way to
// stop halfway — but it is the statement whose effect matters.
func TestBackfillMakesExistingProbesIneligible(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	probeAged(t, s, "hx-sy01-preexisting", old)

	// Simulate a row that existed before the column did: NULL, however old.
	if _, err := s.db.Exec(`UPDATE probes SET last_seen_at = NULL WHERE probe_id = ?`,
		"hx-sy01-preexisting"); err != nil {
		t.Fatalf("clearing last_seen_at: %v", err)
	}
	if got, _ := s.UnseenProbesBefore(cutoff); len(got) != 1 {
		t.Fatal("the setup did not produce a candidate")
	}

	// The migration's second statement.
	if _, err := s.db.Exec(`UPDATE probes SET last_seen_at = created_at WHERE last_seen_at IS NULL`); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	if got, err := s.UnseenProbesBefore(cutoff); err != nil {
		t.Fatalf("UnseenProbesBefore() error = %v", err)
	} else if len(got) != 0 {
		t.Errorf("the backfill left %d pre-existing probe(s) eligible for deletion", len(got))
	}
}

// A probe that has reported is never a candidate, however old it is.
func TestSeenProbesAreNeverCandidates(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	probeAged(t, s, "hx-sy01-aaaaaa", old)

	if err := s.MarkProbeSeen("hx-sy01-aaaaaa", time.Now().UTC()); err != nil {
		t.Fatalf("MarkProbeSeen() error = %v", err)
	}
	got, err := s.UnseenProbesBefore(time.Now().UTC())
	if err != nil {
		t.Fatalf("UnseenProbesBefore() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("a probe that has reported is still a candidate: %s", got[0].ProbeID)
	}
}

// MarkProbeSeen runs on every accepted push, including one whose probe was
// deleted a moment earlier. That is a no-op, not an error: the push has already
// been accepted by the time it is called.
func TestMarkProbeSeenToleratesAMissingProbe(t *testing.T) {
	s := newTestStore(t)
	if err := s.MarkProbeSeen("hx-sy01-gone", time.Now().UTC()); err != nil {
		t.Errorf("MarkProbeSeen() on a missing probe = %v, want nil", err)
	}
}

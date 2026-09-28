package retire

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/tano/cqu-netprobe-gateway/internal/latest"
	"github.com/tano/cqu-netprobe-gateway/internal/store"
)

type fakeLimiter struct{ removed []string }

func (f *fakeLimiter) Remove(probeID string) { f.removed = append(f.removed, probeID) }

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newDeps builds a sweep over an empty database with the window already set to
// thirty days.
func newDeps(t *testing.T, hours int) (Deps, *fakeLimiter) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "retire.db"))
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetProbeRetireTTLHours(hours); err != nil {
		t.Fatalf("SetProbeRetireTTLHours() error = %v", err)
	}

	limiter := &fakeLimiter{}
	return Deps{Store: st, Latest: latest.New(), Limiter: limiter, Logger: quietLogger()}, limiter
}

func addProbe(t *testing.T, d Deps, probeID string, created time.Time) {
	t.Helper()
	err := d.Store.CreateProbe(&store.Probe{
		ProbeID: probeID, TokenHash: "hash-" + probeID,
		CampusCode: "hx", CampusName: "虎溪",
		BuildingGroupCode: "sy", BuildingGroupName: "松园",
		BuildingCode: "sy01", BuildingName: "松园一栋",
		NetworkType: "wired", Enabled: true, CreatedVia: "admin",
		CreatedAt: created, UpdatedAt: created,
	})
	if err != nil {
		t.Fatalf("CreateProbe(%s) error = %v", probeID, err)
	}
}

func stillThere(t *testing.T, d Deps, probeID string) bool {
	t.Helper()
	_, err := d.Store.GetProbe(probeID)
	return err == nil
}

func TestSweepDoesNothingWhileTheWindowIsOff(t *testing.T) {
	d, limiter := newDeps(t, 0)
	now := time.Now().UTC()
	addProbe(t, d, "hx-sy01-aaaaaa", now.Add(-100*24*time.Hour))

	if prev := sweep(context.Background(), d, quietLogger(), now, nil); prev != nil {
		t.Errorf("a disabled sweep returned candidates: %v", prev)
	}
	if !stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Fatal("a probe was deleted while the window was off")
	}
	if len(limiter.removed) != 0 {
		t.Errorf("the limiter was purged while the window was off: %v", limiter.removed)
	}
}

// The first tick a probe appears on only warns. That interval is the operator's
// whole warning that the window they set is about to remove something.
func TestAProbeIsOnlyDeletedOnItsSecondSweep(t *testing.T) {
	d, _ := newDeps(t, 24*30)
	now := time.Now().UTC()
	addProbe(t, d, "hx-sy01-aaaaaa", now.Add(-100*24*time.Hour))

	prev := sweep(context.Background(), d, quietLogger(), now, nil)
	if !stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Fatal("the first sweep deleted a probe; it must only warn")
	}
	if !prev["hx-sy01-aaaaaa"] {
		t.Fatalf("the first sweep did not carry the candidate forward: %v", prev)
	}

	sweep(context.Background(), d, quietLogger(), now, prev)
	if stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Fatal("the second sweep left a probe that should have gone")
	}
}

func TestASweepPurgesTheInMemoryState(t *testing.T) {
	d, limiter := newDeps(t, 24*30)
	now := time.Now().UTC()
	addProbe(t, d, "hx-sy01-aaaaaa", now.Add(-100*24*time.Hour))

	// A stale entry from an earlier run: the probe pushed once, long ago.
	d.Latest.Put("hx-sy01-aaaaaa", nil, now.Add(-200*24*time.Hour))

	prev := sweep(context.Background(), d, quietLogger(), now, nil)
	// Force it past the guard by removing the entry the guard reads.
	d.Latest.Delete("hx-sy01-aaaaaa")
	sweep(context.Background(), d, quietLogger(), now, prev)

	if stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Fatal("the probe survived")
	}
	if len(limiter.removed) != 1 || limiter.removed[0] != "hx-sy01-aaaaaa" {
		t.Errorf("limiter removals = %v, want the deleted probe", limiter.removed)
	}
}

// A probe that pushed but whose last_seen_at write failed still has an in-memory
// entry, because the push handler records it there before it touches the
// database. That entry is what stops the sweep treating a healthy probe as one
// that never reported.
func TestAnInMemoryEntrySparesAProbe(t *testing.T) {
	d, _ := newDeps(t, 24*30)
	now := time.Now().UTC()
	addProbe(t, d, "hx-sy01-aaaaaa", now.Add(-100*24*time.Hour))
	d.Latest.Put("hx-sy01-aaaaaa", nil, now)

	prev := sweep(context.Background(), d, quietLogger(), now, nil)
	sweep(context.Background(), d, quietLogger(), now, prev)

	if !stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Fatal("a probe with a live in-memory entry was deleted")
	}
}

// A window set far too short, or a clock that moved, must not turn one tick into
// an unbounded deletion.
func TestOneSweepDeletesAtMostTheCap(t *testing.T) {
	d, _ := newDeps(t, 24*30)
	now := time.Now().UTC()
	total := maxPerSweep + 10
	for i := 0; i < total; i++ {
		addProbe(t, d, fmt.Sprintf("hx-sy%03d-aaaaaa", i), now.Add(-100*24*time.Hour))
	}

	prev := sweep(context.Background(), d, quietLogger(), now, nil)
	sweep(context.Background(), d, quietLogger(), now, prev)

	left, err := d.Store.UnseenProbesBefore(now)
	if err != nil {
		t.Fatalf("UnseenProbesBefore() error = %v", err)
	}
	if deleted := total - len(left); deleted != maxPerSweep {
		t.Errorf("deleted %d of %d, want exactly the cap of %d", deleted, total, maxPerSweep)
	}
}

func TestASweepWithNoCandidatesDoesNothing(t *testing.T) {
	d, _ := newDeps(t, 24*30)
	now := time.Now().UTC()
	addProbe(t, d, "hx-sy01-aaaaaa", now.Add(-time.Hour)) // far inside the window

	if prev := sweep(context.Background(), d, quietLogger(), now, nil); prev != nil {
		t.Errorf("a sweep with nothing to do returned %v", prev)
	}
	if !stillThere(t, d, "hx-sy01-aaaaaa") {
		t.Error("a probe inside the window was deleted")
	}
}

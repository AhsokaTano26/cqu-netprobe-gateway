// Package retire deletes probes that were created but never reported.
//
// It is the only thing in the gateway that destroys rows on its own, so it is
// built to fail towards keeping them: the window is off until an administrator
// sets one, a probe has to be a candidate on two consecutive sweeps before it is
// touched, anything that has pushed since the process started is skipped, and no
// single sweep deletes more than maxPerSweep.
package retire

import (
	"context"
	"log/slog"
	"time"

	"github.com/tano/cqu-netprobe-gateway/internal/latest"
	"github.com/tano/cqu-netprobe-gateway/internal/store"
)

// DefaultInterval is how often the sweep runs when Deps.Interval is zero.
//
// It is deliberately unrelated to the window itself: the tick decides how
// quickly a *change* is noticed, and with a window measured in days an hourly
// tick is prompt. It is also the latency the two-sweep rule adds.
const DefaultInterval = time.Hour

// maxPerSweep bounds how many probes one tick may delete.
//
// The intended cleanup is a handful of probes that were created and never
// installed. A tick that wants to delete more than this is either a window that
// was set far too short or a clock that moved, and the right answer is to stop
// and say so rather than to act on it — the plaintext tokens are unrecoverable,
// so there is no undo. The remainder is picked up by later ticks, which gives
// the operator an hour per batch to notice.
const maxPerSweep = 25

// Limiter drops a probe's per-probe rate-limit bucket, so a deleted probe leaves
// nothing behind. It is a one-method interface rather than *api.Limiter so this
// package does not depend on the API package.
type Limiter interface {
	Remove(probeID string)
}

// Deps are the sweep's collaborators.
type Deps struct {
	Store   *store.Store
	Latest  *latest.Store
	Limiter Limiter
	Logger  *slog.Logger
	// Now is injectable so a test can place a probe past the window without
	// waiting for one.
	Now func() time.Time
	// Interval is the tick period; zero means DefaultInterval.
	Interval time.Duration
}

// Run sweeps until ctx is cancelled.
func Run(ctx context.Context, d Deps) {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := d.Now
	if now == nil {
		now = time.Now
	}
	interval := d.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// previous is the set of probe ids that were candidates on the last tick. A
	// probe is deleted only once it has been a candidate twice, which costs one
	// interval of latency and buys two things: an operator who has just set a
	// window that is too short gets a full interval of warnings first, and the
	// first tick after every restart is a free dry run — which matters because
	// the in-memory latest store starts empty while the fleet is mid-cycle.
	var previous map[string]bool

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			previous = sweep(ctx, d, logger, now(), previous)
		}
	}
}

// sweep runs one pass and returns the candidate set to compare against next
// time.
func sweep(ctx context.Context, d Deps, logger *slog.Logger, now time.Time,
	previous map[string]bool) map[string]bool {

	hours, err := d.Store.ProbeRetireTTLHours()
	if err != nil {
		logger.Error("retire: cannot read the window; skipping this sweep", "error", err)
		return previous
	}
	if hours == 0 {
		// Off is the default, so this is a normal state rather than a fault, but
		// it is logged at Info once per tick so an operator who expected the
		// sweep to be running can see that it is not.
		logger.Info("retire: no window configured; nothing will be deleted",
			"hint", "set it on /admin/settings")
		return nil
	}

	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	candidates, err := d.Store.UnseenProbesBefore(cutoff)
	if err != nil {
		logger.Error("retire: cannot list candidates; skipping this sweep", "error", err)
		return previous
	}
	if len(candidates) == 0 {
		return nil
	}

	byID := make(map[string]store.Probe, len(candidates))
	current := make(map[string]bool, len(candidates))
	for _, p := range candidates {
		byID[p.ProbeID] = p
		current[p.ProbeID] = true
	}

	// The list is the warning. On the first tick a probe appears in, this is all
	// that happens to it — so a window that is too short shows up here an
	// interval before anything is deleted.
	logger.Warn("retire: probes have never reported and are past the window",
		"count", len(candidates), "window_hours", hours,
		"deletes_next_sweep", countNew(current, previous))

	deleted := 0
	for id := range current {
		if !previous[id] {
			// Seen for the first time; it gets this interval to push or to be
			// noticed by whoever set the window.
			continue
		}
		if deleted >= maxPerSweep {
			logger.Warn("retire: per-sweep limit reached; the rest waits for the next tick",
				"limit", maxPerSweep, "remaining", len(current)-deleted)
			break
		}
		select {
		case <-ctx.Done():
			return current
		default:
		}

		// A probe that pushed but whose last_seen_at write failed still has an
		// entry here, because the push handler records it in memory before it
		// touches the database. Skipping on this is what makes a failed write
		// cost nothing.
		if _, ok := d.Latest.Get(id); ok {
			continue
		}

		gone, err := d.Store.DeleteProbeIfUnseen(id, cutoff)
		if err != nil {
			logger.Error("retire: delete failed; leaving it for the next sweep",
				"probe_id", id, "error", err)
			continue
		}
		if !gone {
			// It pushed between the listing and the delete, and the DELETE
			// carried the eligibility test so it survived.
			continue
		}

		d.Latest.Delete(id)
		if d.Limiter != nil {
			d.Limiter.Remove(id)
		}
		deleted++
		p := byID[id]
		logger.Warn("retire: deleted a probe that never reported",
			"probe_id", id, "campus", p.CampusCode, "building", p.BuildingCode,
			"network_type", p.NetworkType, "description", p.Description,
			"created_at", p.CreatedAt.UTC().Format(time.RFC3339),
			"created_via", p.CreatedVia)
	}

	// Only the candidates that were already candidates last time need to be
	// remembered: a probe that pushed is no longer one.
	return current
}

func countNew(current, previous map[string]bool) int {
	n := 0
	for id := range current {
		if !previous[id] {
			n++
		}
	}
	return n
}

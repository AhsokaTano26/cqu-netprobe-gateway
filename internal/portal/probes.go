package portal

import (
	"net/http"
	"time"

	"github.com/tano/cqu-netprobe-gateway/internal/store"
	"github.com/tano/cqu-netprobe-gateway/internal/webui"
)

// publicProbe is one line of the public list.
//
// It carries display names rather than codes because this page is for people who
// do not know what "spba" means, and it carries nothing else: no token, no
// address, no timestamps, no created_via. The only identifier on the page is the
// probe ID, which is already what the probe reports under.
type publicProbe struct {
	Probe        store.Probe
	Online       bool
	NetworkLabel string
}

// handleProbeList serves the public catalogue of probes that have reported.
//
// "已上线" here means "has reported at least once", not "is reporting right now":
// a catalogue that emptied itself every time a probe rebooted would flicker for
// no reason, and the online badge already says whether it is up at this moment.
// A probe that was created and never installed has never been part of the
// deployment, so it is not part of the catalogue either.
func (s *Server) handleProbeList(w http.ResponseWriter, r *http.Request) {
	probes, err := s.store.ListProbes()
	if err != nil {
		s.logger.Error("failed to list probes", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	labels, _, err := s.store.NetworkTypeLabels()
	if err != nil {
		s.logger.Error("failed to read network type labels", "error", err)
		labels = store.DefaultNetworkTypeLabels()
	}

	now := s.now()
	rows := make([]publicProbe, 0, len(probes))
	for _, p := range probes {
		if p.LastSeenAt.IsZero() {
			continue
		}
		label, ok := labels[p.NetworkType]
		if !ok {
			label = p.NetworkType
		}
		rows = append(rows, publicProbe{Probe: p, Online: s.probeOnline(p, now), NetworkLabel: label})
	}

	perPage := webui.PerPageFromQuery(r.URL.Query().Get("per_page"))
	pg := webui.NewPagination(len(rows), perPage, webui.PageFromQuery(r.URL.Query().Get("page")))
	lo, hi := pg.Bounds()

	webui.Render(w, http.StatusOK, s.templates, "probes.html", webui.PageData{
		Title: "探针", PublicPage: webui.PublicProbes,
		Pages: map[string]any{
			"probes":         rows[lo:hi],
			"perPage":        perPage,
			"perPageOptions": webui.PerPageOptions,
			"pager": webui.Pager{
				Pagination: pg,
				Query:      "/probes?per_page=" + itoa(perPage) + "&",
			},
		},
	})
}

// probeOnline mirrors the admin list's rule and the metrics collector's, so the
// three never disagree about who is up. It reads the persisted last_seen_at, so
// a restart does not blank every badge until the next push.
//
// A disabled probe is not online: it is silent by an administrator's decision
// rather than by a fault, and this page has no way to say which, so it says the
// one that is not a claim about the network.
func (s *Server) probeOnline(p store.Probe, now time.Time) bool {
	if !p.Enabled || p.LastSeenAt.IsZero() {
		return false
	}
	return now.Sub(p.LastSeenAt) <= s.onlineThreshold
}

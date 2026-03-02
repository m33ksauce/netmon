package dashboard

import (
	"net/http"
	"time"

	"github.com/chris/netmon/internal/proto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type metrics struct {
	probeUp       *prometheus.GaugeVec
	pingLatency   *prometheus.GaugeVec
	pingLoss      *prometheus.GaugeVec
	pingReachable *prometheus.GaugeVec
	probeLastSeen *prometheus.GaugeVec
}

func newMetrics() *metrics {
	m := &metrics{
		probeUp: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "netmon",
			Name:      "probe_up",
			Help:      "1 if probe was seen in the last 90 seconds, 0 otherwise.",
		}, []string{"probe_id"}),

		pingLatency: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "netmon",
			Name:      "ping_latency_seconds",
			Help:      "Round-trip ping latency in seconds.",
		}, []string{"probe_id", "target"}),

		pingLoss: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "netmon",
			Name:      "ping_loss_ratio",
			Help:      "Packet loss ratio (0.0 to 1.0).",
		}, []string{"probe_id", "target"}),

		pingReachable: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "netmon",
			Name:      "ping_reachable",
			Help:      "1 if the target is reachable, 0 otherwise.",
		}, []string{"probe_id", "target"}),

		probeLastSeen: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "netmon",
			Name:      "probe_last_seen_timestamp_seconds",
			Help:      "Unix timestamp of when the probe was last seen.",
		}, []string{"probe_id"}),
	}

	prometheus.MustRegister(m.probeUp, m.pingLatency, m.pingLoss, m.pingReachable, m.probeLastSeen)
	return m
}

func (m *metrics) update(probeID string, hb proto.Heartbeat, lastSeen time.Time) {
	up := float64(0)
	if time.Since(lastSeen) < 90*time.Second {
		up = 1
	}
	m.probeUp.WithLabelValues(probeID).Set(up)
	m.probeLastSeen.WithLabelValues(probeID).Set(float64(lastSeen.Unix()))

	for _, pr := range hb.PingResults {
		m.pingLatency.WithLabelValues(probeID, pr.Target).Set(pr.Latency.Seconds())
		m.pingLoss.WithLabelValues(probeID, pr.Target).Set(pr.Loss)

		reachable := float64(0)
		if pr.Reachable {
			reachable = 1
		}
		m.pingReachable.WithLabelValues(probeID, pr.Target).Set(reachable)
	}
}

func (m *metrics) handler() http.Handler {
	return promhttp.Handler()
}

package dashboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"
)

//go:embed static/*
var staticFiles embed.FS

//go:embed static/index.html
var indexHTML string

//go:embed static/probe.html
var probeHTML string

type probeRow struct {
	ID          string
	Status      string
	StatusLabel string
	LocalIPs    string
	PublicIP    string
	Gateway     string
	Uptime      string
	LastSeen    string
	PingResults []pingRow
}

type pingRow struct {
	Target    string
	Latency   string
	Loss      string
	Reachable bool
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	tmpl, err := template.New("index").Parse(indexHTML)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	probes := s.getProbes()
	rows := make([]probeRow, 0, len(probes))
	for id, ps := range probes {
		status := ps.Status()
		var statusLabel string
		switch status {
		case "green":
			statusLabel = "Online"
		case "yellow":
			statusLabel = "Stale"
		default:
			statusLabel = "Offline"
		}

		var pings []pingRow
		for _, pr := range ps.LastHeartbeat.PingResults {
			pings = append(pings, pingRow{
				Target:    pr.Target,
				Latency:   pr.Latency.Round(time.Millisecond).String(),
				Loss:      strings.TrimRight(strings.TrimRight(formatPercent(pr.Loss), "0"), ".") + "%",
				Reachable: pr.Reachable,
			})
		}

		rows = append(rows, probeRow{
			ID:          id,
			Status:      status,
			StatusLabel: statusLabel,
			LocalIPs:    strings.Join(ps.LastHeartbeat.LocalIPs, ", "),
			PublicIP:    ps.LastHeartbeat.PublicIP,
			Gateway:     ps.LastHeartbeat.Gateway,
			Uptime:      ps.LastHeartbeat.Uptime,
			LastSeen:    formatAge(ps.LastSeen),
			PingResults: pings,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })

	tmpl.Execute(w, rows)
}

func (s *Server) handleProbeDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/probe/")
	if id == "" {
		http.NotFound(w, r)
		return
	}

	tmpl, err := template.New("probe").Parse(probeHTML)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ps := s.getProbe(id)
	if ps == nil {
		http.NotFound(w, r)
		return
	}

	type historyRow struct {
		Timestamp string
		Uptime    string
		LocalIPs  string
		PublicIP  string
		Pings     []pingRow
	}

	var history []historyRow
	for i := len(ps.History) - 1; i >= 0; i-- {
		hb := ps.History[i]
		var pings []pingRow
		for _, pr := range hb.PingResults {
			pings = append(pings, pingRow{
				Target:    pr.Target,
				Latency:   pr.Latency.Round(time.Millisecond).String(),
				Loss:      strings.TrimRight(strings.TrimRight(formatPercent(pr.Loss), "0"), ".") + "%",
				Reachable: pr.Reachable,
			})
		}
		history = append(history, historyRow{
			Timestamp: hb.Timestamp.Format("2006-01-02 15:04:05 UTC"),
			Uptime:    hb.Uptime,
			LocalIPs:  strings.Join(hb.LocalIPs, ", "),
			PublicIP:  hb.PublicIP,
			Pings:     pings,
		})
	}

	data := struct {
		ID      string
		State   *ProbeState
		Status  string
		History []historyRow
	}{
		ID:      id,
		State:   ps,
		Status:  ps.Status(),
		History: history,
	}

	tmpl.Execute(w, data)
}

func (s *Server) handleAPIProbes(w http.ResponseWriter, r *http.Request) {
	probes := s.getProbes()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(probes)
}

func formatAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%.0fm ago", d.Minutes())
	default:
		return fmt.Sprintf("%.1fh ago", d.Hours())
	}
}

func formatPercent(f float64) string {
	return fmt.Sprintf("%.1f", f*100)
}

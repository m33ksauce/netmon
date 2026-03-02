package dashboard

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chris/netmon/internal/proto"
	"github.com/chris/netmon/internal/store"
)

//go:embed static/*
var staticFiles embed.FS

var funcMap = template.FuncMap{
	"probeStatus": func(status string) string { return status },
	"statusLabel": func(status string) string {
		switch status {
		case "green":
			return "Online"
		case "yellow":
			return "Stale"
		default:
			return "Offline"
		}
	},
	"formatAge": formatAge,
	"formatLatency": func(d time.Duration) string {
		return d.Round(time.Millisecond).String()
	},
	"formatLoss": func(f float64) string {
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", f*100), "0"), ".") + "%"
	},
	"joinStrings": strings.Join,
}

func (s *Server) initTemplates() {
	// Parse shared templates (layout + partials)
	shared := template.Must(
		template.New("").Funcs(funcMap).ParseFS(staticFiles,
			"static/templates/layout.html",
			"static/templates/index_rows.html",
			"static/templates/probe_current.html",
			"static/templates/probe_history.html",
		),
	)

	s.tmpl = map[string]*template.Template{
		// Each page clones the shared set and adds its page-specific template
		"index": template.Must(template.Must(shared.Clone()).ParseFS(staticFiles, "static/templates/index.html")),
		"probe": template.Must(template.Must(shared.Clone()).ParseFS(staticFiles, "static/templates/probe.html")),
		// Partials use the shared set directly
		"partials": shared,
	}
}

// --- View types ---

type probeRow struct {
	ID          string
	Status      string
	StatusLabel string
	LocalIPs    []string
	PublicIP    string
	Gateway     string
	Uptime      string
	LastSeen    string
	PingResults []proto.PingResult
}

type historyRow struct {
	Timestamp   string
	Uptime      string
	LocalIPs    []string
	PublicIP    string
	PingResults []proto.PingResult
}

type historyData struct {
	Records    []historyRow
	HasMore    bool
	NextCursor int64
	ProbeID    string
}

type probeCurrentData struct {
	LocalIPs    []string
	PublicIP    string
	Gateway     string
	Uptime      string
	PingResults []proto.PingResult
}

// --- Full page handlers ---

type indexData struct {
	Probes  []probeRow
	Total   int
	Online  int
	Stale   int
	Offline int
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	rows, err := s.buildProbeRows()
	if err != nil {
		log.Printf("Failed to load probes: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	data := buildIndexData(rows)
	if err := s.tmpl["index"].ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("Template error: %v", err)
	}
}

func (s *Server) handleProbeDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/probe/")
	if id == "" {
		http.NotFound(w, r)
		return
	}

	lastSeen, err := s.store.LastSeen(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	records, _, err := s.store.ProbeHistory(id, 1, 0)
	if err != nil {
		log.Printf("Failed to load probe state: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	status := probeStatusFromTime(lastSeen)
	current := probeCurrentFromRecords(records)

	data := struct {
		ID          string
		Status      string
		CurrentData probeCurrentData
		LocalIPs    []string
		PublicIP    string
		Gateway     string
		Uptime      string
		PingResults []proto.PingResult
	}{
		ID:          id,
		Status:      status,
		CurrentData: current,
		LocalIPs:    current.LocalIPs,
		PublicIP:    current.PublicIP,
		Gateway:     current.Gateway,
		Uptime:      current.Uptime,
		PingResults: current.PingResults,
	}

	if err := s.tmpl["probe"].ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("Template error: %v", err)
	}
}

// --- Partial handlers for htmx ---

func (s *Server) handleIndexRows(w http.ResponseWriter, r *http.Request) {
	rows, err := s.buildProbeRows()
	if err != nil {
		log.Printf("Failed to load probes: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := s.tmpl["partials"].ExecuteTemplate(w, "index_rows", rows); err != nil {
		log.Printf("Template error: %v", err)
	}
}

func (s *Server) handleProbeCurrent(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}

	records, _, err := s.store.ProbeHistory(id, 1, 0)
	if err != nil || len(records) == 0 {
		http.NotFound(w, r)
		return
	}

	current := probeCurrentFromRecords(records)
	if err := s.tmpl["partials"].ExecuteTemplate(w, "probe_current", current); err != nil {
		log.Printf("Template error: %v", err)
	}
}

func (s *Server) handleProbeHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 && v <= 100 {
			limit = v
		}
	}

	var cursor int64
	if c := r.URL.Query().Get("cursor"); c != "" {
		if v, err := strconv.ParseInt(c, 10, 64); err == nil {
			cursor = v
		}
	}

	records, hasMore, err := s.store.ProbeHistory(id, limit, cursor)
	if err != nil {
		log.Printf("Failed to load probe history: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	hd := buildHistoryData(id, records, hasMore)
	if err := s.tmpl["partials"].ExecuteTemplate(w, "probe_history", hd); err != nil {
		log.Printf("Template error: %v", err)
	}
}

// --- JSON API handlers ---

func (s *Server) handleAPIProbes(w http.ResponseWriter, r *http.Request) {
	snapshots, err := s.store.LatestHeartbeats()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(snapshots)
}

func (s *Server) handleAPIProbeHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}

	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")

	// Time-range mode: start and end are RFC3339
	if startStr != "" && endStr != "" {
		start, err := time.Parse(time.RFC3339, startStr)
		if err != nil {
			http.Error(w, "invalid start time", http.StatusBadRequest)
			return
		}
		end, err := time.Parse(time.RFC3339, endStr)
		if err != nil {
			http.Error(w, "invalid end time", http.StatusBadRequest)
			return
		}

		records, err := s.store.ProbeHistoryByTime(id, start, end, 2000)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if records == nil {
			records = []store.HeartbeatRecord{}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Records []store.HeartbeatRecord `json:"records"`
		}{Records: records})
		return
	}

	// Cursor-based mode (existing behavior)
	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 && v <= 100 {
			limit = v
		}
	}

	var cursor int64
	if c := r.URL.Query().Get("cursor"); c != "" {
		if v, err := strconv.ParseInt(c, 10, 64); err == nil {
			cursor = v
		}
	}

	records, hasMore, err := s.store.ProbeHistory(id, limit, cursor)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	resp := struct {
		Records []store.HeartbeatRecord `json:"records"`
		HasMore bool                    `json:"has_more"`
	}{Records: records, HasMore: hasMore}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// --- Helpers ---

func (s *Server) buildProbeRows() ([]probeRow, error) {
	snapshots, err := s.store.LatestHeartbeats()
	if err != nil {
		return nil, err
	}

	rows := make([]probeRow, 0, len(snapshots))
	for _, snap := range snapshots {
		var sl string
		switch snap.Status {
		case "green":
			sl = "Online"
		case "yellow":
			sl = "Stale"
		default:
			sl = "Offline"
		}

		rows = append(rows, probeRow{
			ID:          snap.ProbeID,
			Status:      snap.Status,
			StatusLabel: sl,
			LocalIPs:    snap.Heartbeat.LocalIPs,
			PublicIP:    snap.Heartbeat.PublicIP,
			Gateway:     snap.Heartbeat.Gateway,
			Uptime:      snap.Heartbeat.Uptime,
			LastSeen:    formatAge(snap.LastSeen),
			PingResults: snap.Heartbeat.PingResults,
		})
	}
	return rows, nil
}

func probeStatusFromTime(lastSeen time.Time) string {
	age := time.Since(lastSeen)
	switch {
	case age < 90*time.Second:
		return "green"
	case age < 5*time.Minute:
		return "yellow"
	default:
		return "red"
	}
}

func probeCurrentFromRecords(records []store.HeartbeatRecord) probeCurrentData {
	if len(records) == 0 {
		return probeCurrentData{}
	}
	r := records[0]
	return probeCurrentData{
		LocalIPs:    r.LocalIPs,
		PublicIP:    r.PublicIP,
		Gateway:     r.Gateway,
		Uptime:      r.Uptime,
		PingResults: r.PingResults,
	}
}

func buildHistoryData(probeID string, records []store.HeartbeatRecord, hasMore bool) historyData {
	hRows := make([]historyRow, 0, len(records))
	var lastID int64
	for _, r := range records {
		hRows = append(hRows, historyRow{
			Timestamp:   r.Timestamp.Format("2006-01-02 15:04:05 UTC"),
			Uptime:      r.Uptime,
			LocalIPs:    r.LocalIPs,
			PublicIP:    r.PublicIP,
			PingResults: r.PingResults,
		})
		lastID = r.ID
	}
	return historyData{
		Records:    hRows,
		HasMore:    hasMore,
		NextCursor: lastID,
		ProbeID:    probeID,
	}
}

func buildIndexData(rows []probeRow) indexData {
	var online, stale, offline int
	for _, r := range rows {
		switch r.Status {
		case "green":
			online++
		case "yellow":
			stale++
		default:
			offline++
		}
	}
	return indexData{
		Probes:  rows,
		Total:   len(rows),
		Online:  online,
		Stale:   stale,
		Offline: offline,
	}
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

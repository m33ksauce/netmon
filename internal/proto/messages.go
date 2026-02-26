package proto

import "time"

type Heartbeat struct {
	ProbeID     string       `json:"probe_id"`
	Timestamp   time.Time    `json:"timestamp"`
	Uptime      string       `json:"uptime"`
	LocalIPs    []string     `json:"local_ips"`
	PublicIP    string       `json:"public_ip"`
	Gateway     string       `json:"gateway"`
	PingResults []PingResult `json:"ping_results"`
}

type PingResult struct {
	Target    string        `json:"target"`
	Latency   time.Duration `json:"latency"`
	Loss      float64       `json:"loss"`
	Reachable bool          `json:"reachable"`
}

type Alert struct {
	ProbeID   string    `json:"probe_id"`
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"` // "ip_changed", "target_down", "target_up"
	Message   string    `json:"message"`
	Old       string    `json:"old,omitempty"`
	New       string    `json:"new,omitempty"`
}

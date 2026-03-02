package store

import (
	"database/sql"
	"strings"
	"time"

	"github.com/chris/netmon/internal/proto"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS heartbeats (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    probe_id    TEXT NOT NULL,
    timestamp   TEXT NOT NULL,
    uptime      TEXT NOT NULL,
    local_ips   TEXT NOT NULL,
    public_ip   TEXT NOT NULL,
    gateway     TEXT NOT NULL,
    received_at TEXT NOT NULL,
    UNIQUE(probe_id, timestamp)
);
CREATE INDEX IF NOT EXISTS idx_hb_probe_time ON heartbeats(probe_id, timestamp DESC);

CREATE TABLE IF NOT EXISTS ping_results (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    heartbeat_id INTEGER NOT NULL REFERENCES heartbeats(id) ON DELETE CASCADE,
    target       TEXT    NOT NULL,
    latency_ns   INTEGER NOT NULL,
    loss         REAL    NOT NULL,
    reachable    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_pings_hb ON ping_results(heartbeat_id);
`

type Store struct {
	db *sql.DB
}

type ProbeSnapshot struct {
	ProbeID    string
	Status     string
	LastSeen   time.Time
	Heartbeat  proto.Heartbeat
	ReceivedAt time.Time
}

type HeartbeatRecord struct {
	ID          int64              `json:"id"`
	ProbeID     string             `json:"probe_id"`
	Timestamp   time.Time          `json:"timestamp"`
	Uptime      string             `json:"uptime"`
	LocalIPs    []string           `json:"local_ips"`
	PublicIP    string             `json:"public_ip"`
	Gateway     string             `json:"gateway"`
	ReceivedAt  time.Time          `json:"received_at"`
	PingResults []proto.PingResult `json:"ping_results"`
}

func New(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA foreign_keys=ON",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) InsertHeartbeat(hb proto.Heartbeat, receivedAt time.Time) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`INSERT OR IGNORE INTO heartbeats (probe_id, timestamp, uptime, local_ips, public_ip, gateway, received_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hb.ProbeID,
		hb.Timestamp.UTC().Format(time.RFC3339Nano),
		hb.Uptime,
		strings.Join(hb.LocalIPs, ","),
		hb.PublicIP,
		hb.Gateway,
		receivedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return 0, err
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		// INSERT OR IGNORE hit the unique constraint — duplicate heartbeat
		return 0, nil
	}

	hbID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	for _, pr := range hb.PingResults {
		reachable := 0
		if pr.Reachable {
			reachable = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO ping_results (heartbeat_id, target, latency_ns, loss, reachable)
			 VALUES (?, ?, ?, ?, ?)`,
			hbID, pr.Target, int64(pr.Latency), pr.Loss, reachable,
		); err != nil {
			return 0, err
		}
	}

	return hbID, tx.Commit()
}

func (s *Store) LatestHeartbeats() ([]ProbeSnapshot, error) {
	rows, err := s.db.Query(`
		SELECT h.id, h.probe_id, h.timestamp, h.uptime, h.local_ips, h.public_ip, h.gateway, h.received_at
		FROM heartbeats h
		INNER JOIN (
			SELECT probe_id, MAX(id) AS max_id
			FROM heartbeats
			GROUP BY probe_id
		) latest ON h.id = latest.max_id
		ORDER BY h.probe_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var snapshots []ProbeSnapshot
	for rows.Next() {
		var (
			hbID      int64
			probeID   string
			tsStr     string
			uptime    string
			localIPs  string
			publicIP  string
			gateway   string
			recvAtStr string
		)
		if err := rows.Scan(&hbID, &probeID, &tsStr, &uptime, &localIPs, &publicIP, &gateway, &recvAtStr); err != nil {
			return nil, err
		}

		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		recvAt, _ := time.Parse(time.RFC3339Nano, recvAtStr)

		pings, err := s.loadPings(hbID)
		if err != nil {
			return nil, err
		}

		var ips []string
		if localIPs != "" {
			ips = strings.Split(localIPs, ",")
		}

		hb := proto.Heartbeat{
			ProbeID:     probeID,
			Timestamp:   ts,
			Uptime:      uptime,
			LocalIPs:    ips,
			PublicIP:     publicIP,
			Gateway:     gateway,
			PingResults: pings,
		}

		status := probeStatus(recvAt)

		snapshots = append(snapshots, ProbeSnapshot{
			ProbeID:    probeID,
			Status:     status,
			LastSeen:   recvAt,
			Heartbeat:  hb,
			ReceivedAt: recvAt,
		})
	}
	return snapshots, rows.Err()
}

func (s *Store) ProbeHistory(probeID string, limit int, cursor int64) ([]HeartbeatRecord, bool, error) {
	query := `
		SELECT id, probe_id, timestamp, uptime, local_ips, public_ip, gateway, received_at
		FROM heartbeats
		WHERE probe_id = ?`
	args := []any{probeID}

	if cursor > 0 {
		query += ` AND id < ?`
		args = append(args, cursor)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1) // fetch one extra to determine hasMore

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var records []HeartbeatRecord
	for rows.Next() {
		var (
			id        int64
			pid       string
			tsStr     string
			uptime    string
			localIPs  string
			publicIP  string
			gateway   string
			recvAtStr string
		)
		if err := rows.Scan(&id, &pid, &tsStr, &uptime, &localIPs, &publicIP, &gateway, &recvAtStr); err != nil {
			return nil, false, err
		}

		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		recvAt, _ := time.Parse(time.RFC3339Nano, recvAtStr)

		pings, err := s.loadPings(id)
		if err != nil {
			return nil, false, err
		}

		var ips []string
		if localIPs != "" {
			ips = strings.Split(localIPs, ",")
		}

		records = append(records, HeartbeatRecord{
			ID:          id,
			ProbeID:     pid,
			Timestamp:   ts,
			Uptime:      uptime,
			LocalIPs:    ips,
			PublicIP:     publicIP,
			Gateway:     gateway,
			ReceivedAt:  recvAt,
			PingResults: pings,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	return records, hasMore, nil
}

func (s *Store) ProbeHistoryByTime(probeID string, start, end time.Time, limit int) ([]HeartbeatRecord, error) {
	rows, err := s.db.Query(`
		SELECT id, probe_id, timestamp, uptime, local_ips, public_ip, gateway, received_at
		FROM heartbeats
		WHERE probe_id = ? AND timestamp >= ? AND timestamp <= ?
		ORDER BY timestamp ASC
		LIMIT ?`,
		probeID,
		start.UTC().Format(time.RFC3339Nano),
		end.UTC().Format(time.RFC3339Nano),
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []HeartbeatRecord
	for rows.Next() {
		var (
			id        int64
			pid       string
			tsStr     string
			uptime    string
			localIPs  string
			publicIP  string
			gateway   string
			recvAtStr string
		)
		if err := rows.Scan(&id, &pid, &tsStr, &uptime, &localIPs, &publicIP, &gateway, &recvAtStr); err != nil {
			return nil, err
		}

		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		recvAt, _ := time.Parse(time.RFC3339Nano, recvAtStr)

		pings, err := s.loadPings(id)
		if err != nil {
			return nil, err
		}

		var ips []string
		if localIPs != "" {
			ips = strings.Split(localIPs, ",")
		}

		records = append(records, HeartbeatRecord{
			ID:          id,
			ProbeID:     pid,
			Timestamp:   ts,
			Uptime:      uptime,
			LocalIPs:    ips,
			PublicIP:    publicIP,
			Gateway:     gateway,
			ReceivedAt:  recvAt,
			PingResults: pings,
		})
	}
	return records, rows.Err()
}

func (s *Store) LastSeen(probeID string) (time.Time, error) {
	var recvAtStr string
	err := s.db.QueryRow(
		`SELECT received_at FROM heartbeats WHERE probe_id = ? ORDER BY id DESC LIMIT 1`,
		probeID,
	).Scan(&recvAtStr)
	if err != nil {
		return time.Time{}, err
	}
	t, _ := time.Parse(time.RFC3339Nano, recvAtStr)
	return t, nil
}

func (s *Store) Prune(retention time.Duration) (int64, error) {
	cutoff := time.Now().Add(-retention).UTC().Format(time.RFC3339Nano)
	res, err := s.db.Exec(`DELETE FROM heartbeats WHERE received_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) loadPings(heartbeatID int64) ([]proto.PingResult, error) {
	rows, err := s.db.Query(
		`SELECT target, latency_ns, loss, reachable FROM ping_results WHERE heartbeat_id = ?`,
		heartbeatID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pings []proto.PingResult
	for rows.Next() {
		var (
			target    string
			latencyNs int64
			loss      float64
			reachable int
		)
		if err := rows.Scan(&target, &latencyNs, &loss, &reachable); err != nil {
			return nil, err
		}
		pings = append(pings, proto.PingResult{
			Target:    target,
			Latency:   time.Duration(latencyNs),
			Loss:      loss,
			Reachable: reachable != 0,
		})
	}
	return pings, rows.Err()
}

func probeStatus(lastSeen time.Time) string {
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

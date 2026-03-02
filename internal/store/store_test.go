package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chris/netmon/internal/proto"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := New(dbPath)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestInsertAndLatest(t *testing.T) {
	s := testStore(t)

	hb := proto.Heartbeat{
		ProbeID:   "probe-1",
		Timestamp: time.Now().UTC().Truncate(time.Millisecond),
		Uptime:    "1d 2h",
		LocalIPs:  []string{"192.168.1.10", "10.0.0.5"},
		PublicIP:  "1.2.3.4",
		Gateway:   "192.168.1.1",
		PingResults: []proto.PingResult{
			{Target: "8.8.8.8", Latency: 15 * time.Millisecond, Loss: 0.0, Reachable: true},
			{Target: "1.1.1.1", Latency: 0, Loss: 1.0, Reachable: false},
		},
	}

	id, err := s.InsertHeartbeat(hb, time.Now())
	if err != nil {
		t.Fatalf("InsertHeartbeat: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero heartbeat ID")
	}

	snaps, err := s.LatestHeartbeats()
	if err != nil {
		t.Fatalf("LatestHeartbeats: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot, got %d", len(snaps))
	}
	snap := snaps[0]
	if snap.ProbeID != "probe-1" {
		t.Errorf("probe ID = %q, want %q", snap.ProbeID, "probe-1")
	}
	if snap.Heartbeat.PublicIP != "1.2.3.4" {
		t.Errorf("public IP = %q, want %q", snap.Heartbeat.PublicIP, "1.2.3.4")
	}
	if len(snap.Heartbeat.PingResults) != 2 {
		t.Fatalf("expected 2 pings, got %d", len(snap.Heartbeat.PingResults))
	}
	if snap.Heartbeat.PingResults[0].Latency != 15*time.Millisecond {
		t.Errorf("latency = %v, want %v", snap.Heartbeat.PingResults[0].Latency, 15*time.Millisecond)
	}
	if snap.Heartbeat.PingResults[1].Reachable {
		t.Error("expected second ping to be unreachable")
	}
}

func TestDuplicateHeartbeat(t *testing.T) {
	s := testStore(t)

	ts := time.Now().UTC().Truncate(time.Millisecond)
	hb := proto.Heartbeat{
		ProbeID:   "probe-1",
		Timestamp: ts,
		Uptime:    "1h",
	}

	id1, err := s.InsertHeartbeat(hb, time.Now())
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if id1 == 0 {
		t.Fatal("expected non-zero ID on first insert")
	}

	// Same probe_id + timestamp → should be ignored
	id2, err := s.InsertHeartbeat(hb, time.Now())
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}
	if id2 != 0 {
		t.Errorf("expected 0 ID for duplicate, got %d", id2)
	}
}

func TestProbeHistory(t *testing.T) {
	s := testStore(t)

	// Insert 5 heartbeats
	base := time.Now().UTC().Truncate(time.Millisecond)
	for i := 0; i < 5; i++ {
		hb := proto.Heartbeat{
			ProbeID:   "probe-1",
			Timestamp: base.Add(time.Duration(i) * time.Minute),
			Uptime:    "1h",
			PublicIP:  "1.2.3.4",
		}
		if _, err := s.InsertHeartbeat(hb, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	// Fetch first page (limit 3)
	records, hasMore, err := s.ProbeHistory("probe-1", 3, 0)
	if err != nil {
		t.Fatalf("ProbeHistory: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("expected 3 records, got %d", len(records))
	}
	if !hasMore {
		t.Error("expected hasMore=true")
	}

	// Fetch second page using cursor
	cursor := records[len(records)-1].ID
	records2, hasMore2, err := s.ProbeHistory("probe-1", 3, cursor)
	if err != nil {
		t.Fatalf("ProbeHistory page 2: %v", err)
	}
	if len(records2) != 2 {
		t.Fatalf("expected 2 records on page 2, got %d", len(records2))
	}
	if hasMore2 {
		t.Error("expected hasMore=false on last page")
	}
}

func TestPrune(t *testing.T) {
	s := testStore(t)

	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now()

	hbOld := proto.Heartbeat{
		ProbeID:   "probe-1",
		Timestamp: old,
		Uptime:    "1h",
	}
	hbNew := proto.Heartbeat{
		ProbeID:   "probe-1",
		Timestamp: recent,
		Uptime:    "2h",
	}

	if _, err := s.InsertHeartbeat(hbOld, old); err != nil {
		t.Fatalf("insert old: %v", err)
	}
	if _, err := s.InsertHeartbeat(hbNew, recent); err != nil {
		t.Fatalf("insert new: %v", err)
	}

	deleted, err := s.Prune(24 * time.Hour)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if deleted != 1 {
		t.Errorf("expected 1 deleted, got %d", deleted)
	}

	records, _, err := s.ProbeHistory("probe-1", 10, 0)
	if err != nil {
		t.Fatalf("ProbeHistory after prune: %v", err)
	}
	if len(records) != 1 {
		t.Errorf("expected 1 record after prune, got %d", len(records))
	}
}

func TestProbeHistoryByTime(t *testing.T) {
	s := testStore(t)

	base := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		hb := proto.Heartbeat{
			ProbeID:   "probe-1",
			Timestamp: ts,
			Uptime:    "1h",
			PublicIP:  "1.2.3.4",
			PingResults: []proto.PingResult{
				{Target: "8.8.8.8", Latency: time.Duration(10+i) * time.Millisecond, Loss: 0, Reachable: true},
			},
		}
		if _, err := s.InsertHeartbeat(hb, ts); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	t.Run("within range", func(t *testing.T) {
		start := base.Add(2 * time.Minute)
		end := base.Add(6 * time.Minute)
		records, err := s.ProbeHistoryByTime("probe-1", start, end, 2000)
		if err != nil {
			t.Fatalf("ProbeHistoryByTime: %v", err)
		}
		if len(records) != 5 {
			t.Fatalf("expected 5 records, got %d", len(records))
		}
		// Verify ASC order
		if !records[0].Timestamp.Before(records[len(records)-1].Timestamp) {
			t.Error("expected ascending timestamp order")
		}
		// Verify ping results are loaded
		if len(records[0].PingResults) != 1 {
			t.Errorf("expected 1 ping result, got %d", len(records[0].PingResults))
		}
	})

	t.Run("boundary inclusive", func(t *testing.T) {
		// Exact boundary timestamps should be included
		start := base
		end := base
		records, err := s.ProbeHistoryByTime("probe-1", start, end, 2000)
		if err != nil {
			t.Fatalf("ProbeHistoryByTime: %v", err)
		}
		if len(records) != 1 {
			t.Fatalf("expected 1 record at exact boundary, got %d", len(records))
		}
	})

	t.Run("empty range", func(t *testing.T) {
		start := base.Add(-2 * time.Hour)
		end := base.Add(-1 * time.Hour)
		records, err := s.ProbeHistoryByTime("probe-1", start, end, 2000)
		if err != nil {
			t.Fatalf("ProbeHistoryByTime: %v", err)
		}
		if len(records) != 0 {
			t.Fatalf("expected 0 records, got %d", len(records))
		}
	})

	t.Run("limit enforcement", func(t *testing.T) {
		start := base
		end := base.Add(9 * time.Minute)
		records, err := s.ProbeHistoryByTime("probe-1", start, end, 3)
		if err != nil {
			t.Fatalf("ProbeHistoryByTime: %v", err)
		}
		if len(records) != 3 {
			t.Fatalf("expected 3 records (limit), got %d", len(records))
		}
	})
}

func TestLastSeen(t *testing.T) {
	s := testStore(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	hb := proto.Heartbeat{
		ProbeID:   "probe-1",
		Timestamp: now,
		Uptime:    "1h",
	}

	if _, err := s.InsertHeartbeat(hb, now); err != nil {
		t.Fatalf("insert: %v", err)
	}

	ls, err := s.LastSeen("probe-1")
	if err != nil {
		t.Fatalf("LastSeen: %v", err)
	}
	if !ls.Equal(now) {
		t.Errorf("LastSeen = %v, want %v", ls, now)
	}
}

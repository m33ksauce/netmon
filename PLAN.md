# Network Monitor — Implementation Plan

## Context

Build a distributed network monitoring system where Raspberry Pi Zero 2 W probes collect uptime/IP data (and optionally DHCP packets), report to a dedicated home hub server over Tailscale via NATS with JetStream. NATS was chosen specifically for robust store-and-forward during extended outages (1+ day). Written in Go for a single static binary per component.

## Architecture

```
┌─────────────────────┐         Tailscale          ┌──────────────────────────┐
│   RPi Probe (each)  │◄──────────────────────────►│   Hub Server (home RPi)  │
│                     │      NATS client conn       │                          │
│  probe binary       │─────────────────────────────│  nats-server + JetStream │
│  + bbolt local queue│                             │  hub binary (dashboard)  │
└─────────────────────┘                             └──────────────────────────┘
```

**Two binaries, one NATS server:**
- **`probe`** — runs on each RPi Zero 2 W, collects data, publishes to hub NATS
- **`hub`** — runs on the home server alongside `nats-server`, serves a web dashboard
- **`nats-server`** — installed separately on the hub (not embedded), runs JetStream with file-backed persistence

The probe is a pure NATS client (not a leaf node), keeping its RAM footprint minimal on the Zero 2 W. Store-and-forward during outages is handled by a local bbolt queue in the probe binary.

## Project Structure

```
netmon/
├── cmd/
│   ├── probe/main.go           # Probe entry point
│   └── hub/main.go             # Hub/dashboard entry point
├── internal/
│   ├── collector/
│   │   ├── uptime.go           # Ping-based uptime checks
│   │   ├── ipinfo.go           # Local/public IP, gateway, DNS
│   │   └── dhcp.go             # DHCP capture (build tag: dhcp)
│   ├── publish/
│   │   ├── publisher.go        # NATS publish with auto-reconnect
│   │   └── queue.go            # bbolt store-and-forward queue
│   ├── dashboard/
│   │   ├── server.go           # HTTP server + NATS subscriber
│   │   ├── handlers.go         # Route handlers
│   │   └── static/             # Embedded HTML/CSS (Go embed)
│   │       ├── index.html
│   │       └── style.css
│   └── proto/
│       └── messages.go         # Shared message types
├── deploy/
│   ├── nats-server.conf        # NATS server config for hub
│   ├── probe.service           # systemd unit
│   └── hub.service             # systemd unit
├── go.mod
├── Makefile                    # Build targets including cross-compile
└── README.md
```

## NATS Design

**Subjects:**
- `probe.<probeID>.heartbeat` — periodic uptime/IP snapshot (every 60s)
- `probe.<probeID>.dhcp` — DHCP events (stretch goal)
- `probe.<probeID>.alert` — state changes (IP changed, target went down)

**Stream:** `PROBES` — captures `probe.>`, file-backed, 30-day retention

**JetStream config:** max 1 GB storage (tunable), discard old policy

## Message Types

```go
type Heartbeat struct {
    ProbeID   string    // hostname or user-configured ID
    Timestamp time.Time
    Uptime    string    // system uptime
    LocalIPs  []string  // all non-loopback IPs
    PublicIP  string    // via external lookup (cached, refreshed every 5 min)
    Gateway   string
    PingResults []PingResult // per-target latency + packet loss
}

type PingResult struct {
    Target    string
    Latency   time.Duration
    Loss      float64  // 0.0–1.0
    Reachable bool
}

type DHCPEvent struct {  // stretch goal
    ProbeID   string
    Timestamp time.Time
    Type      string   // discover, offer, request, ack, nak
    ClientMAC string
    Hostname  string
    RequestIP string
    AssignedIP string
    ServerIP  string
    RawPacket []byte   // optional
}
```

## Store-and-Forward (probe-side)

Uses **bbolt** (Go-native embedded KV, no CGO) as a write-ahead log:
1. Probe collects data, serializes to JSON
2. If NATS connected: publish to JetStream, await ack
3. If NATS disconnected or publish fails: write to bbolt bucket with monotonic key
4. On NATS reconnect: drain bbolt queue in order, delete entries after successful ack
5. bbolt DB stored at `/var/lib/netmon/queue.db`

This keeps the probe's memory usage low (~5-10 MB total) vs running a local NATS leaf node (~15-30 MB).

## Dashboard (hub-side)

Lightweight Go HTTP server using `html/template` + embedded static files:
- **Probe list page** — table of all probes with: ID, status (green/yellow/red based on last heartbeat age), current IPs, uptime, last seen
- **Probe detail page** — heartbeat history, ping results over time, DHCP events (stretch)
- **Live updates** via Server-Sent Events (SSE) — hub subscribes to NATS `probe.>` and pushes to connected browsers
- Styled with minimal CSS (no JS framework, no build step)
- Runs on port 8080 by default

## DHCP Capture (stretch goal)

- Behind Go build tag `//go:build dhcp` so the default build has no CGO dependency
- Uses `gopacket` + `libpcap` to sniff UDP ports 67/68
- Requires `libpcap-dev` on the RPi and root/`CAP_NET_RAW`
- Cross-compilation needs a Docker-based build (ARM + CGO + libpcap)
- Parses DHCP fields from packet layers, publishes as `DHCPEvent`

## Build & Deploy

**Makefile targets:**
- `make build` — builds both binaries for local arch
- `make build-probe-arm64` — cross-compiles probe for linux/arm64 (RPi Zero 2 W)
- `make build-hub-arm64` — cross-compiles hub for linux/arm64
- `make build-dhcp-arm64` — cross-compiles probe with DHCP tag (requires Docker for CGO)

**Deployment (per probe):**
1. Install Tailscale, join tailnet
2. Copy `probe` binary to `/usr/local/bin/netmon-probe`
3. Copy `probe.service` to `/etc/systemd/system/`
4. Configure via `/etc/netmon/probe.yaml` (NATS URL, probe ID, ping targets)
5. `systemctl enable --now netmon-probe`

**Deployment (hub):**
1. Install Tailscale, install `nats-server` (from NATS releases)
2. Copy `nats-server.conf` to `/etc/nats/`
3. Copy `hub` binary to `/usr/local/bin/netmon-hub`
4. Copy `hub.service` to `/etc/systemd/system/`
5. `systemctl enable --now nats-server netmon-hub`

## Configuration

Probe config (`/etc/netmon/probe.yaml`):
```yaml
probe_id: "living-room"          # defaults to hostname
nats_url: "nats://hub:4222"      # hub's Tailscale IP/hostname
heartbeat_interval: 60s
ping_targets:
  - "1.1.1.1"
  - "8.8.8.8"
  - "192.168.1.1"               # local gateway
public_ip_check_interval: 5m
```

## Implementation Order

### Phase 1 — Skeleton + NATS plumbing
1. `go mod init`, project structure, Makefile
2. Message types in `internal/proto/messages.go`
3. NATS publisher with reconnect handling in `internal/publish/publisher.go`
4. bbolt queue in `internal/publish/queue.go`
5. Minimal `cmd/probe/main.go` that publishes a test heartbeat
6. `deploy/nats-server.conf` with JetStream enabled
7. **Verify:** run nats-server locally, run probe, confirm messages land in stream

### Phase 2 — Collectors
8. IP info collector (`net.Interfaces()`, gateway detection, public IP via HTTP)
9. Uptime collector (parse `/proc/uptime`)
10. Ping collector (ICMP via `pro-bing` library, no root needed)
11. Wire collectors into probe main loop with configurable interval
12. **Verify:** probe publishes real heartbeats to NATS, inspect with `nats stream view`

### Phase 3 — Store-and-forward
13. Integrate bbolt queue — write to queue on disconnect, drain on reconnect
14. **Verify:** start probe, kill nats-server, wait, restart nats-server, confirm queued messages arrive

### Phase 4 — Hub dashboard
15. NATS subscriber that tracks probe state
16. HTTP server with embedded templates
17. Probe list page with status indicators
18. Probe detail page with history
19. SSE endpoint for live updates
20. **Verify:** open dashboard in browser, see live probe data updating

### Phase 5 — Deployment packaging
21. systemd unit files for probe and hub
22. YAML config loading
23. Makefile cross-compilation targets
24. **Verify:** deploy to actual RPi, confirm end-to-end over Tailscale

### Phase 6 (stretch) — DHCP capture
25. gopacket-based DHCP listener behind build tag
26. Docker-based cross-compilation for CGO
27. **Verify:** see DHCP events in NATS stream and dashboard

## Key Dependencies

| Package | Purpose |
|---|---|
| `github.com/nats-io/nats.go` | NATS client |
| `go.etcd.io/bbolt` | Local store-and-forward queue |
| `github.com/prometheus-community/pro-bing` | ICMP ping without root |
| `gopkg.in/yaml.v3` | Config file parsing |
| `github.com/google/gopacket` | DHCP capture (stretch, CGO) |

## Verification (end-to-end)

1. Start `nats-server` on hub with JetStream config
2. Start `netmon-hub` dashboard on hub
3. Start `netmon-probe` on a probe RPi (or locally for dev)
4. Open dashboard at `http://hub:8080` — see probe appear with green status
5. Kill `nats-server`, wait 2+ minutes, restart — confirm queued heartbeats arrive and dashboard backfills
6. `nats stream info PROBES` — confirm message count and retention

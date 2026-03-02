# netmon

Distributed network monitor for Raspberry Pi. Probes collect uptime, IP, and ping data, report to a central hub over Tailscale via NATS JetStream. Single static Go binary per component.

```
┌─────────────────────┐         Tailscale          ┌──────────────────────────┐
│   RPi Probe (each)  │◄──────────────────────────►│   Hub Server (home RPi)  │
│                     │      NATS client conn       │                          │
│  probe binary       │─────────────────────────────│  nats-server + JetStream │
│  + bbolt local queue│                             │  hub binary (dashboard)  │
└─────────────────────┘                             └──────────────────────────┘
```

## Build

Requires Go 1.21+.

```sh
# Local (for testing on your Mac)
make build

# Cross-compile for Raspberry Pi (linux/arm64)
make build-probe-arm64
make build-hub-arm64
```

Binaries land in `bin/`.

## Hub setup (one Raspberry Pi on your home network)

### 1. Install Tailscale

```sh
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
```

### 2. Install NATS server

```sh
# Download latest from https://github.com/nats-io/nats-server/releases
# For RPi (arm64):
wget https://github.com/nats-io/nats-server/releases/download/v2.10.24/nats-server-v2.10.24-linux-arm64.tar.gz
tar xzf nats-server-*.tar.gz
sudo cp nats-server-*/nats-server /usr/local/bin/
```

### 3. Configure NATS

```sh
sudo mkdir -p /etc/nats /var/lib/nats/jetstream /var/log/nats
sudo cp deploy/nats-server.conf /etc/nats/
```

### 4. Deploy the hub binary

```sh
sudo cp bin/hub-linux-arm64 /usr/local/bin/netmon-hub
```

Optionally create a config at `/etc/netmon/hub.yaml`:

```yaml
nats_url: "nats://localhost:4222"
listen_addr: ":8080"
```

### 5. Install systemd services

```sh
sudo useradd -r -s /usr/sbin/nologin netmon

# NATS server (if you don't already have one)
sudo tee /etc/systemd/system/nats-server.service > /dev/null <<'EOF'
[Unit]
Description=NATS Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/nats-server -c /etc/nats/nats-server.conf
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

# Hub dashboard
sudo cp deploy/hub.service /etc/systemd/system/

sudo systemctl daemon-reload
sudo systemctl enable --now nats-server netmon-hub
```

The dashboard is now at **http://\<hub-tailscale-ip\>:8080**.

## Probe setup (each remote Raspberry Pi)

### 1. Install Tailscale

```sh
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
```

### 2. Deploy the probe binary

```sh
sudo cp bin/probe-linux-arm64 /usr/local/bin/netmon-probe
```

### 3. Configure

```sh
sudo mkdir -p /etc/netmon /var/lib/netmon
```

Create `/etc/netmon/probe.yaml`:

```yaml
probe_id: "living-room"            # name for this probe (defaults to hostname)
nats_url: "nats://<hub-tailscale-ip>:4222"
heartbeat_interval: 60s
ping_targets:
  - "1.1.1.1"                      # Cloudflare DNS
  - "8.8.8.8"                      # Google DNS
  - "192.168.1.1"                  # your local gateway
public_ip_check_interval: 5m
queue_path: "/var/lib/netmon/queue.db"
```

Replace `<hub-tailscale-ip>` with the Tailscale IP or MagicDNS hostname of your hub.

### 4. Install systemd service

```sh
sudo useradd -r -s /usr/sbin/nologin netmon
sudo cp deploy/probe.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now netmon-probe
```

### 5. Verify

```sh
# Check probe is running
sudo journalctl -u netmon-probe -f

# On the hub, check NATS stream
nats stream info PROBES

# Open dashboard
open http://<hub-tailscale-ip>:8080
```

## How it works

- **Probe** collects system uptime, local/public IPs, gateway, and pings configured targets every 60s
- Publishes heartbeats to NATS JetStream on `probe.<id>.heartbeat`
- If NATS is unreachable (network outage), messages queue locally in a bbolt database and drain automatically on reconnect
- **Hub** subscribes to `probe.>`, tracks probe state in memory, serves a web dashboard with live SSE updates
- Probe status: green (<90s since last heartbeat), yellow (<5min), red (>5min)

## Kubernetes (local)

Run the full stack (NATS, hub, Prometheus, Grafana) locally in [kind](https://kind.sigs.k8s.io/). Remote RPi probes connect over Tailscale to `localhost:4222`.

**Prerequisites:** Docker, kind, kubectl

```sh
# 1. Create the kind cluster with port mappings
make kind-cluster

# 2. Build the hub image, load it into kind, and apply all manifests
make k8s-up

# 3. Verify pods are running
kubectl -n netmon get pods
```

**Exposed ports:**

| Port | Service |
|---|---|
| `localhost:8080` | Hub dashboard |
| `localhost:3000` | Grafana (admin/admin, anonymous viewer) |
| `localhost:4222` | NATS (for RPi probes via Tailscale) |

Point a remote probe at `nats://<your-tailscale-ip>:4222` and it will appear in both the hub dashboard and Grafana.

The hub exposes Prometheus metrics at `/metrics` — Prometheus scrapes this automatically in the k8s stack.

```sh
# Tear down
make k8s-down
```

## Local development

Run everything on your Mac for testing:

```sh
# Terminal 1: start NATS
nats-server -c deploy/nats-server.conf

# Terminal 2: start hub
./bin/hub

# Terminal 3: start a probe (uses defaults: localhost NATS, hostname as probe ID)
./bin/probe
```

Open http://localhost:8080 to see the dashboard.

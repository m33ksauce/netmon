#!/usr/bin/env bash
set -euo pipefail

HOST="${1:-100.103.149.56}"
BINARY="netmon-hub"
REMOTE_BIN="/usr/local/bin/${BINARY}"
SERVICE="netmon-hub"

cd "$(dirname "$0")/.."

echo "==> Building hub for linux/arm (v7)..."
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o "bin/hub-linux-arm7" ./cmd/hub

echo "==> Copying binary to ${HOST}..."
scp "bin/hub-linux-arm7" "${HOST}:/tmp/${BINARY}"

echo "==> Installing and restarting on ${HOST}..."
ssh "${HOST}" "
    sudo mv /tmp/${BINARY} ${REMOTE_BIN} &&
    sudo chmod +x ${REMOTE_BIN} &&
    sudo systemctl restart ${SERVICE}
"

echo "==> Verifying..."
ssh "${HOST}" "sudo systemctl is-active ${SERVICE} && ${REMOTE_BIN} -h 2>&1 | head -1 || true"

echo "==> Done. Hub deployed to ${HOST}."

#!/usr/bin/env bash
# Starts the wallet's API and worker and the simulator on http://localhost:8090, against the environment of make up.
# Ctrl-C stops the three.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="$(mktemp -d)"
pids=()
cleanup() { for p in "${pids[@]:-}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; rm -rf "$BIN"; }
trap cleanup EXIT INT TERM

if ! curl -fs localhost:8081/healthz >/dev/null 2>&1; then
  echo "the mocks are not running: start them with make up" >&2
  exit 1
fi

# the wallet's servers require a client certificate (phase 8): the API serves over mTLS, the simulator presents the operator's,
# and the public QR code locations, which payers read with no certificate, stay on their own plain port
(cd "$ROOT" && make -s pki-wallet >/dev/null)
PKI="$ROOT/.pki"
export WALLET_SERVER_MTLS=on WALLET_SERVER_CERT="$PKI/wallet-api-server-chain.pem" WALLET_SERVER_KEY="$PKI/keys/wallet-api-server.key" \
  WALLET_TLS_ROOTS="$PKI/root.pem" WALLET_QR_ADDR=":9092" WALLET_PUBLIC_HOST="localhost:9092"
export SIM_WALLET_TLS_CERT="$PKI/operator-simulator-chain.pem" SIM_WALLET_TLS_KEY="$PKI/keys/operator-simulator.key" \
  SIM_WALLET_TLS_ROOTS="$PKI/root.pem" SIM_WALLET_TLS_SERVER_NAME=wallet-h SIM_WALLET_PIX_URL="https://localhost:9091"

(cd "$ROOT/wallet" && go build -o "$BIN/api" ./cmd/api && go build -o "$BIN/worker" ./cmd/worker)
(cd "$ROOT/simulator" && go build -o "$BIN/simulator" .)

"$BIN/api" 2>&1 | sed 's/^/[api] /' & pids+=($!)
"$BIN/worker" 2>&1 | sed 's/^/[worker] /' & pids+=($!)
(cd "$ROOT/simulator" && "$BIN/simulator" 2>&1 | sed 's/^/[simulator] /') & pids+=($!)

echo "simulator: http://localhost:8090   grafana: http://localhost:3000"
wait

#!/usr/bin/env bash
# Starts the wallet's API and worker and the simulator on http://localhost:8090, against the environment of make setup.
# Ctrl-C stops the three.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="$(mktemp -d)"
pids=()
cleanup() { for p in "${pids[@]:-}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; rm -rf "$BIN"; }
trap cleanup EXIT INT TERM

# in PKI mode the public ports require a client certificate, so only the admin ports answer in plain HTTP
if curl -fs localhost:8081/healthz >/dev/null 2>&1; then
  PKI_MODE=off
elif curl -fs localhost:9081/healthz >/dev/null 2>&1; then
  PKI_MODE=on
else
  echo "the mocks are not running: start them with make setup" >&2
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

# with the mocks in PKI mode, the wallet uses its certificates towards them and the simulator reads their admin ports
if [ "$PKI_MODE" = on ]; then
  export WALLET_PKI_MODE=on WALLET_TLS_CERT="$PKI/certs/wallet-pic.pem" WALLET_TLS_KEY="$PKI/keys/wallet-pic.key" \
    WALLET_PIA_CERT="$PKI/certs/wallet-pia.pem" WALLET_PIA_KEY="$PKI/keys/wallet-pia.key" \
    WALLET_DICT_SERVER_NAME=dict-h WALLET_SPI_SERVER_NAME=spi-h \
    WALLET_QR_CERT="$PKI/wallet-qr-chain.pem" WALLET_QR_KEY="$PKI/keys/wallet-qr.key" \
    WALLET_QR_SIGN_CERT="$PKI/wallet-jws-chain.pem" WALLET_QR_SIGN_KEY="$PKI/keys/wallet-jws.key" \
    WALLET_QR_HOSTS="spi-h=127.0.0.1,wallet-h=127.0.0.1" WALLET_PUBLIC_HOST="wallet-h:9092" \
    DICT_BASE_URL="https://localhost:8080/api/v2" SPI_BASE_URL="https://localhost:8081/api/v1"
  export SIM_PKI_DIR="$PKI" SIM_DICT_URL="http://localhost:9080" SIM_SPI_URL="http://localhost:9081"
fi

# the users' notifications, to the mock of make setup
export WALLET_NOTIFICATION_URL="${WALLET_NOTIFICATION_URL:-http://localhost:8083}"

# the account holder the wallet initiates payments at, the mock of make setup
export WALLET_OPENFINANCE_URL="${WALLET_OPENFINANCE_URL:-http://localhost:8084/open-banking/payments/v4}"
# webhooks may point at a receiver on this machine
export WALLET_WEBHOOK_ALLOW_HTTP=true WALLET_WEBHOOK_ALLOW_PRIVATE=true
# scenarios move the clock to make deadlines come
# the back-office page acts as this supervisor; for local use only
export WALLET_BACKOFFICE_OPERATORS='[{"name":"analyst","role":"analyst","token":"dev-analyst-token-00"},{"name":"supervisor","role":"supervisor","token":"dev-supervisor-token"}]'
export WALLET_CLOCK_CONTROL=true WALLET_SCHEDULE_EVERY=1s

(cd "$ROOT/wallet" && go build -o "$BIN/api" ./cmd/api && go build -o "$BIN/worker" ./cmd/worker)
(cd "$ROOT/simulator" && go build -o "$BIN/simulator" .)

"$BIN/api" 2>&1 | sed 's/^/[api] /' & pids+=($!)
"$BIN/worker" 2>&1 | sed 's/^/[worker] /' & pids+=($!)
(cd "$ROOT/simulator" && "$BIN/simulator" 2>&1 | sed 's/^/[simulator] /') & pids+=($!)

echo "simulator: http://localhost:8090   grafana: http://localhost:3000"
wait

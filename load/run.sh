#!/usr/bin/env bash
# Runs the load scripts against the environment of `PKI_MODE=off make up`: starts the wallet's API and worker on a
# throwaway schema, runs each script, prints its percentiles and leaves one JSON per script in $LOAD_OUT.
#   LOAD_DURATION (60s)  LOAD_VUS (10)  LOAD_OUT (load/out)  WALLET_SRC (wallet/, to measure another checkout)
# The wallet's ports must be free: stop make sim first.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SRC="${WALLET_SRC:-$ROOT/wallet}"
mkdir -p "${LOAD_OUT:-$ROOT/load/out}"
export LOAD_OUT="$(cd "${LOAD_OUT:-$ROOT/load/out}" && pwd)"
scripts=("$@")
[ $# -gt 0 ] || scripts=(resolve pay-book pay-spi statement cob)

command -v k6 >/dev/null || { echo "k6 is needed: https://grafana.com/docs/k6/latest/set-up/install-k6/" >&2; exit 1; }
curl -fs localhost:8081/healthz >/dev/null || { echo "the mocks are not running: PKI_MODE=off make up" >&2; exit 1; }
for port in 9090 9091; do
  if (exec 3<>"/dev/tcp/localhost/$port") 2>/dev/null; then echo "port $port is taken: stop the wallet running there" >&2; exit 1; fi
done

BIN="$(mktemp -d)"
SCHEMA="load_$(date +%s)_$$"
pids=()
sql() { (cd "$ROOT/wallet" && docker compose exec -T postgres psql -q -U wallet -d wallet -c "set client_min_messages=warning; $1" >/dev/null); }
cleanup() {
  if ((${#pids[@]})); then kill "${pids[@]}" 2>/dev/null || true; wait "${pids[@]}" 2>/dev/null || true; fi
  sql "DROP SCHEMA IF EXISTS $SCHEMA CASCADE" || true
  rm -rf "$BIN"
}
trap cleanup EXIT

(cd "$SRC" && go build -o "$BIN/" ./cmd/api ./cmd/worker ./cmd/seed)
sql "CREATE SCHEMA $SCHEMA"
export WALLET_DATABASE_URL="postgres://wallet:wallet@localhost:5434/wallet?sslmode=disable&search_path=$SCHEMA"
# one account pays as fast as it can: no velocity or night cap in the way. Telemetry stays as configured.
export WALLET_VELOCITY_MAX=100000000 WALLET_LIMIT_NIGHT_CENTS=10000000
"$BIN/seed" >"$BIN/seed.log" 2>&1 || { cat "$BIN/seed.log" >&2; exit 1; }
"$BIN/api" >"$LOAD_OUT/api.log" 2>&1 & pids+=($!)
"$BIN/worker" >"$LOAD_OUT/worker.log" 2>&1 & pids+=($!)
for _ in $(seq 1 100); do (exec 3<>/dev/tcp/localhost/9091) 2>/dev/null && break; sleep 0.2; done

rc=0
for name in "${scripts[@]}"; do
  (cd "$ROOT/load" && k6 run --quiet "$name.js") || rc=1
done
exit $rc

#!/usr/bin/env bash
# Runs the end-to-end tests: starts PostgreSQL for the DICT mock and the SPI mock, loads the seed data, starts both
# mocks and runs e2e/closing_test.go against them (the mocks together). Then starts the wallet's API and its worker on a
# throwaway schema of the wallet's PostgreSQL, pointed at those mocks, and runs wallet/e2e against them (the wallet's
# flows). Needs Docker and Go.
#
#   make e2e
#
# The mocks listen on 18080 (DICT) and 18081 (SPI) and the wallet on 19090 (gRPC) and 19091 (API Pix), so what you already have running on the
# usual ports is not touched. The wallet leg uses its own schema in the wallet's database, dropped at the end, so the data
# of `make up` stays. The SPI runs with a 2-second payment timeout, to try the timeout scenario without a 40-second wait.
# The PostgreSQL containers are left running; stop them with `make db-down` in mock/dict and mock/spi, and
# `docker compose down` in wallet/.
#
# With WALLET_COVERDIR set, the wallet's binaries are built with -cover and write their coverage there (see coverage.sh).
# With E2E_LOG_DIR set, the logs of the mocks, the API and the worker are copied there at the end.
set -euo pipefail
export OTEL_SDK_DISABLED="${OTEL_SDK_DISABLED:-true}" # the throwaway run has no collector

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DICT_PORT="${DICT_PORT:-18080}"
SPI_PORT="${SPI_PORT:-18081}"
WALLET_PORT="${WALLET_PORT:-19090}"
WALLET_HTTP_PORT="${WALLET_HTTP_PORT:-19091}"
WALLET_QR_PORT="${WALLET_QR_PORT:-19092}"
TIMEOUT="${PIX_E2E_TIMEOUT:-2s}"
SCHEMA=""
# PKI_MODE=on (the default) runs everything with mTLS and XML signatures; off keeps the header identity.
PKI_MODE="${PKI_MODE:-on}"
STA_PORT="${STA_PORT:-18082}"
DICT_ADMIN_PORT="${DICT_ADMIN_PORT:-19080}"
SPI_ADMIN_PORT="${SPI_ADMIN_PORT:-19081}"
DICT_SCHEME=http SPI_SCHEME=http
DICT_ADMIN_URL="http://localhost:$DICT_PORT"
SPI_ADMIN_URL="http://localhost:$SPI_PORT"
if [ "$PKI_MODE" = "on" ]; then
  DICT_SCHEME=https SPI_SCHEME=https
  DICT_ADMIN_URL="http://localhost:$DICT_ADMIN_PORT"
  SPI_ADMIN_URL="http://localhost:$SPI_ADMIN_PORT"
fi
SPI_QR_PORT="${SPI_QR_PORT:-19083}"
NOTIFICATION_PORT="${NOTIFICATION_PORT:-18083}"
OPENFINANCE_PORT="${OPENFINANCE_PORT:-18084}"
DICT_API="$DICT_SCHEME://localhost:$DICT_PORT"
SPI_API="$SPI_SCHEME://localhost:$SPI_PORT"

WORK="$(mktemp -d)"
pids=()
cleanup() {
  if [ -x "$WORK/wallet-ctl" ]; then "$WORK/wallet-ctl" stop api; "$WORK/wallet-ctl" stop worker; fi
  for pid in "${pids[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  # a covered binary writes its counters when it exits, so wait for it
  for pid in "${pids[@]:-}"; do wait "$pid" 2>/dev/null || true; done
  if [ -n "$SCHEMA" ]; then
    (cd "$ROOT/wallet" && docker compose exec -T postgres psql -q -U wallet -d wallet -c "DROP SCHEMA IF EXISTS $SCHEMA CASCADE") >/dev/null 2>&1 || true
  fi
  if [ -n "${E2E_LOG_DIR:-}" ]; then mkdir -p "$E2E_LOG_DIR" && cp "$WORK"/*.log "$E2E_LOG_DIR"/ 2>/dev/null || true; fi
  rm -rf "$WORK"
}
trap cleanup EXIT

wait_healthy() { # url name
  for _ in $(seq 1 100); do
    if curl -fs "$1/healthz" >/dev/null 2>&1; then return 0; fi
    sleep 0.2
  done
  echo "$2 did not become healthy; its log:" >&2
  tail -n 30 "$WORK/$2.log" >&2 || true
  return 1
}

echo "==> starting PostgreSQL"
(cd "$ROOT/mock/dict" && docker compose up -d --wait postgres)
(cd "$ROOT/mock/spi" && docker compose up -d --wait postgres)
(cd "$ROOT/wallet" && docker compose up -d --wait)
(cd "$ROOT/mock/notification" && docker compose up -d --wait postgres)
(cd "$ROOT/mock/openfinance" && docker compose up -d --wait postgres)

echo "==> building"
(cd "$ROOT/mock/dict" && go build -race -o "$WORK/dict" ./cmd/dict && go build -o "$WORK/dict-seed" ./cmd/seed)
(cd "$ROOT/mock/spi" && go build -race -o "$WORK/spi" ./cmd/spi && go build -o "$WORK/spi-seed" ./cmd/seed)
COVER=()
if [ -n "${WALLET_COVERDIR:-}" ]; then
  mkdir -p "$WALLET_COVERDIR"
  COVER=(-cover "-coverpkg=./internal/...,./cmd/...")
fi
(cd "$ROOT/wallet" && for c in api worker seed accounts reports keys med; do go build -race ${COVER[@]+"${COVER[@]}"} -o "$WORK/wallet-$c" "./cmd/$c" || exit 1; done)

(cd "$ROOT/mock/notification" && go build -race -o "$WORK/notification" ./cmd/notification)
(cd "$ROOT/mock/openfinance" && go build -race -o "$WORK/openfinance" ./cmd/openfinance)

echo "==> loading the seed data"
"$WORK/dict-seed"
"$WORK/spi-seed"

PKI="$ROOT/.pki"
if [ "$PKI_MODE" = "on" ]; then
  echo "==> starting the STA and making the certificates"
  (cd "$ROOT/mock/sta" && docker compose up -d --wait postgres && go build -race -o "$WORK/sta" ./cmd/sta)
  (cd "$ROOT" && make -s pki >/dev/null)
  PKI_ROOT="$PKI/root.pem" PKI_INTERMEDIATE="$PKI/intermediate.pem" STA_ADDR=":$STA_PORT" \
    STA_OPERATORS='[{"name":"proponente","role":"proponent","token":"dev-proponent"},{"name":"confirmador","role":"confirmacao","token":"dev-confirmacao"}]' \
    STA_SWEEP_EVERY=1s STA_NOTICE_LEAD=1s "$WORK/sta" >"$WORK/sta.log" 2>&1 &
  pids+=("$!")
  wait_healthy "http://localhost:$STA_PORT" sta
  participants="99000001:wallet:Wallet 99000002:alfa:Banco_Alfa 99000003:beta:Banco_Beta"
  for ispb in 00123456 00234567 00345678 00456789 00567890 00678901 00999999; do
    participants="$participants $ispb:e2e-$ispb:Banco_$ispb"
  done
  STA_URL="http://localhost:$STA_PORT" PKI_PARTICIPANTS="$participants" "$ROOT/scripts/pki-seed.sh"
  # the mocks are reached as localhost, and checked under the homologation name e2e-h
  if [ ! -f "$PKI/certs/e2e-server.pem" ]; then
    (cd "$ROOT/pki" && go run . issue --name e2e-server --type bc-channel --ispb 00038166 --env t --host e2e-h --dir "$PKI" >/dev/null)
  fi
  cat "$PKI/certs/e2e-server.pem" "$PKI/intermediate.pem" >"$PKI/e2e-server-chain.pem"
  export PKI_MODE PKI_ROOT="$PKI/root.pem" PKI_INTERMEDIATE="$PKI/intermediate.pem" PKI_SIM_DIR="$PKI" \
    PKI_SERVER_CERT="$PKI/e2e-server-chain.pem" PKI_SERVER_KEY="$PKI/keys/e2e-server.key" \
    PKI_SIGN_CERT="$PKI/certs/bc-sign.pem" PKI_SIGN_KEY="$PKI/keys/bc-sign.key" STA_URL="http://localhost:$STA_PORT"
  # the certificate scenarios cannot wait a minute for a list to be read again
  export PKI_REFRESH=2s PKI_MIN_REFRESH=1s
  (cd "$ROOT/pki" && go build -o "$WORK/pki-tool" .)
  # the wallet signs with a copy, which the scenarios replace
  mkdir -p "$WORK/certs" && cp "$PKI/certs/wallet-pia.pem" "$PKI/keys/wallet-pia.key" "$WORK/certs/"
  export WALLET_E2E_PKI_TOOL="$WORK/pki-tool" WALLET_E2E_CERTS="$WORK/certs" WALLET_E2E_STA_URL="http://localhost:$STA_PORT"
  export DICT_ADMIN_ADDR=":$DICT_ADMIN_PORT" SPI_ADMIN_ADDR=":$SPI_ADMIN_PORT"
  export E2E_PKI_DIR="$PKI"
  # the QR code sites have homologation host names, mapped to this machine
  export SPI_QR_ADDR=":$SPI_QR_PORT" SPI_QR_CERT="$PKI/spi-qr-chain.pem" SPI_QR_KEY="$PKI/keys/spi-qr.key"
fi
export PKI_MODE

# the wallet, its worker and its ops commands
export DICT_BASE_URL="$DICT_API/api/v2" SPI_BASE_URL="$SPI_API/api/v1"

SPI_SITE="$SPI_ADMIN_URL" QR_HOST="localhost:$WALLET_QR_PORT" QR_SCHEME=http
if [ "$PKI_MODE" = "on" ]; then
  SPI_SITE="https://spi-h:$SPI_QR_PORT" QR_HOST="wallet-h:$WALLET_QR_PORT" QR_SCHEME=https
fi

echo "==> starting the mocks"
DICT_ADDR=":$DICT_PORT" "$WORK/dict" >"$WORK/dict.log" 2>&1 &
pids+=("$!")
SPI_ADDR=":$SPI_PORT" SPI_PUBLIC_URL="$SPI_SITE" SPI_POLL_WAIT=1s SPI_TIMEOUT="$TIMEOUT" SPI_DICT_URL="$DICT_ADMIN_URL" "$WORK/spi" >"$WORK/spi.log" 2>&1 &
pids+=("$!")
wait_healthy "$DICT_ADMIN_URL" dict
wait_healthy "$SPI_ADMIN_URL" spi
NOTIFICATION_URL="http://localhost:$NOTIFICATION_PORT"
NOTIFICATION_ADDR=":$NOTIFICATION_PORT" "$WORK/notification" >"$WORK/notification.log" 2>&1 &
pids+=("$!")
wait_healthy "$NOTIFICATION_URL" notification
curl -fsS -X POST "$NOTIFICATION_URL/mock/reset" >/dev/null
OPENFINANCE_URL="http://localhost:$OPENFINANCE_PORT"
OPENFINANCE_ADDR=":$OPENFINANCE_PORT" "$WORK/openfinance" >"$WORK/openfinance.log" 2>&1 &
pids+=("$!")
wait_healthy "$OPENFINANCE_URL" openfinance
curl -fsS -X POST "$OPENFINANCE_URL/mock/reset" >/dev/null

echo "==> running the closing test"
rc=0
(cd "$ROOT/e2e" && DICT_URL="$DICT_API" SPI_URL="$SPI_API" DICT_ADMIN_URL="$DICT_ADMIN_URL" SPI_ADMIN_URL="$SPI_ADMIN_URL" \
  PIX_E2E_TIMEOUT="$TIMEOUT" \
  go test -race -count=1 -v ./...) || rc=$?

if [ "$rc" -eq 0 ]; then
  echo "==> starting the wallet on a throwaway schema"
  SCHEMA="e2e_$(date +%s)_$$"
  (cd "$ROOT/wallet" && docker compose exec -T postgres psql -q -U wallet -d wallet -c "CREATE SCHEMA $SCHEMA")
  export WALLET_DATABASE_URL="postgres://wallet:wallet@localhost:5434/wallet?sslmode=disable&search_path=$SCHEMA"
  # a payment can be scheduled for today, and the worker executes it within a second (Pix Agendado)
  export WALLET_WEBHOOK_ALLOW_HTTP=true WALLET_WEBHOOK_ALLOW_PRIVATE=true WALLET_SCHEDULE_ALLOW_TODAY=true WALLET_SCHEDULE_RUN_AT=00:00 WALLET_SCHEDULE_EVERY=1s
  # no night cap, so the run does not depend on the hour; a short delay, so a raised limit can be seen in force
  export WALLET_NOTIFICATION_URL="$NOTIFICATION_URL"
  export WALLET_OPENFINANCE_URL="$OPENFINANCE_URL/open-banking/payments/v4"
  export WALLET_BACKOFFICE_ADDR="127.0.0.1:${WALLET_BACKOFFICE_PORT:-19093}"
  export WALLET_BACKOFFICE_OPERATORS='[{"name":"e2e-analyst","role":"analyst","token":"e2e-analyst-token-00"},{"name":"e2e-supervisor","role":"supervisor","token":"e2e-supervisor-token"}]'
  export WALLET_LIMIT_NIGHT_CENTS=10000000
  # the tests pay from the same accounts far faster than a person; velocity is tested on PostgreSQL
  export WALLET_VELOCITY_MAX=100000 WALLET_CLOCK_CONTROL=true
  # a charge with a due date (cobv) can be made already late, to see its fine and interest (Pix Cobrança)
  export WALLET_COBV_ALLOW_PAST_DUE=true
  if [ -n "${WALLET_COVERDIR:-}" ]; then export GOCOVERDIR="$WALLET_COVERDIR"; fi
  # the wallet's servers require a client certificate (phase 8); the public QR code locations stay on their own port
  (cd "$ROOT" && make -s pki-wallet >/dev/null)
  if [ "$PKI_MODE" = "on" ]; then
    export WALLET_PKI_MODE=on WALLET_TLS_CERT="$PKI/certs/wallet-pic.pem" WALLET_TLS_KEY="$PKI/keys/wallet-pic.key" \
      WALLET_QR_CERT="$PKI/wallet-qr-chain.pem" WALLET_QR_KEY="$PKI/keys/wallet-qr.key" \
      WALLET_QR_SIGN_CERT="$PKI/wallet-jws-chain.pem" WALLET_QR_SIGN_KEY="$PKI/keys/wallet-jws.key" \
      WALLET_QR_HOSTS="spi-h=127.0.0.1,wallet-h=127.0.0.1" WALLET_PIA_CERT="$WORK/certs/wallet-pia.pem" WALLET_PIA_KEY="$WORK/certs/wallet-pia.key" WALLET_STA_URL="http://localhost:$STA_PORT" WALLET_TLS_SERVER_NAME=e2e-h
  fi
  export WALLET_SERVER_MTLS=on WALLET_SERVER_CERT="$PKI/wallet-api-server-chain.pem" WALLET_SERVER_KEY="$PKI/keys/wallet-api-server.key" \
    WALLET_TLS_ROOTS="$PKI/root.pem" WALLET_QR_ADDR=":$WALLET_QR_PORT"
  "$WORK/wallet-seed"
  export WALLET_GRPC_ADDR=":$WALLET_PORT" WALLET_HTTP_ADDR=":$WALLET_HTTP_PORT" WALLET_PUBLIC_HOST="$QR_HOST" \
    WALLET_QR_LOCATION_SCHEME=http DICT_BASE_URL="$DICT_API/api/v2" SPI_BASE_URL="$SPI_API/api/v1"
  # wallet-ctl starts and kills the wallet's two processes, here and in the chaos tests
  cat >"$WORK/wallet-ctl" <<CTL
#!/usr/bin/env bash
# usage: wallet-ctl start|kill|stop api|worker
pidfile="$WORK/\$2.pid"
log="$WORK/wallet.log"
[ "\$2" = worker ] && log="$WORK/wallet-worker.log"
# a covered binary only writes its counters when it is asked to stop
hard=-9
[ -n "${WALLET_COVERDIR:-}" ] && hard=-TERM
case "\$1" in
  start)
    "$WORK/wallet-\$2" >>"\$log" 2>&1 </dev/null &
    echo \$! >"\$pidfile"
    if [ "\$2" = api ]; then
      for port in $WALLET_PORT $WALLET_HTTP_PORT $WALLET_QR_PORT; do
        for _ in \$(seq 1 50); do (exec 3<>"/dev/tcp/localhost/\$port") 2>/dev/null && break; sleep 0.2; done
      done
    fi ;;
  kill | stop)
    [ -f "\$pidfile" ] || exit 0
    pid="\$(cat "\$pidfile")"
    sig=-TERM
    [ "\$1" = kill ] && sig=\$hard
    kill \$sig "\$pid" 2>/dev/null
    for _ in \$(seq 1 100); do kill -0 "\$pid" 2>/dev/null || break; sleep 0.1; done
    rm -f "\$pidfile" ;;
esac
CTL
  chmod +x "$WORK/wallet-ctl"
  "$WORK/wallet-ctl" start api
  # the API has applied the migrations by now; the worker settles the payments
  "$WORK/wallet-ctl" start worker

  echo "==> running the wallet end-to-end tests"
  (cd "$ROOT/wallet" && WALLET_E2E_NOTIFICATION_URL="$NOTIFICATION_URL" WALLET_E2E_OPENFINANCE_URL="$OPENFINANCE_URL" WALLET_E2E_BACKOFFICE_URL="http://$WALLET_BACKOFFICE_ADDR" WALLET_E2E_GRPC_ADDR="localhost:$WALLET_PORT" WALLET_E2E_PIX_API_URL="https://localhost:$WALLET_HTTP_PORT" WALLET_E2E_QR_URL="$QR_SCHEME://$QR_HOST" \
    WALLET_E2E_CERT_DIR="$PKI" WALLET_E2E_TLS_SERVER_NAME=wallet-h WALLET_E2E_DICT_URL="$DICT_API/api/v2" \
    WALLET_E2E_SPI_URL="$SPI_API/api/v1" WALLET_E2E_DICT_ADMIN_URL="$DICT_ADMIN_URL" WALLET_E2E_SPI_ADMIN_URL="$SPI_ADMIN_URL" WALLET_E2E_BIN="$WORK" WALLET_E2E_CTL="$WORK/wallet-ctl" WALLET_E2E_DATABASE_URL="$WALLET_DATABASE_URL" \
    go test -race -count=1 -v ./e2e) || rc=$?

  echo "==> running the scenarios"
  # the wallet takes a client certificate either way; the DICT only with the mocks in PKI mode
  SCN_TLS=(SIM_WALLET_TLS_CERT="$PKI/operator-simulator-chain.pem" SIM_WALLET_TLS_KEY="$PKI/keys/operator-simulator.key"
    SIM_WALLET_TLS_ROOTS="$PKI/root.pem" SIM_WALLET_TLS_SERVER_NAME=wallet-h)
  if [ "$PKI_MODE" = "on" ]; then
    SCN_TLS+=(SIM_PKI_DIR="$PKI" SIM_DICT_API_URL="$DICT_API" SIM_DICT_SERVER_NAME=e2e-h)
  fi
  (cd "$ROOT/simulator" && env ${SCN_TLS[@]+"${SCN_TLS[@]}"} SIM_WALLET_ADDR="localhost:$WALLET_PORT" SIM_DICT_URL="$DICT_ADMIN_URL" \
    SIM_SPI_URL="$SPI_ADMIN_URL" go test -race -count=1 -v ./scenarios) || rc=$?
fi

# the servers run with the race detector, which only reports in their logs
if grep -l 'WARNING: DATA RACE' "$WORK"/*.log >/dev/null 2>&1; then
  echo "==> a server has a data race:" >&2
  grep -h -A40 -m3 'WARNING: DATA RACE' "$WORK"/*.log >&2
  rc=1
fi

# no log may carry a tax id of the seeds in full
ids="$(cat "$ROOT"/wallet/internal/seed/*.go "$ROOT"/mock/dict/internal/seed/*.go | grep -ohE '"([0-9]{11}|[0-9]{14})"' | tr -d '"' | sort -u)"
if [ -z "$ids" ]; then
  echo "no tax id found in the seeds" >&2
  rc=1
elif leaked="$(grep -HnwF "$ids" "$WORK"/*.log | head -5)" && [ -n "$leaked" ]; then
  echo "==> a log has a seeded tax id in full:" >&2
  echo "$leaked" >&2
  rc=1
fi

if [ "$rc" -ne 0 ]; then
  echo "==> a test failed; the logs:" >&2
  tail -n 30 "$WORK/dict.log" "$WORK/spi.log" "$WORK/sta.log" "$WORK/wallet.log" "$WORK/wallet-worker.log" "$WORK/openfinance.log" >&2 2>/dev/null || true
fi
exit "$rc"

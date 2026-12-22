#!/usr/bin/env bash
# Disaster recovery drill: backs up the wallet's database, restores it into an empty one and checks that nothing was
# lost and that the books add up. Prints how long each step took. Needs make setup (or make up in wallet/) and nothing
# writing to the database while it runs.
#
#   ./deploy/dr-drill.sh [file to keep the backup in]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
COPY=wallet_dr_drill
BACKUP="${1:-$(mktemp)}"
pg() { (cd "$ROOT/wallet" && docker compose exec -T postgres "$@"); }
counts() {
  pg psql -U wallet -d "$1" -Atc "SELECT table_name || ' ' || (xpath('/row/c/text()',
    query_to_xml(format('SELECT count(*) AS c FROM %I', table_name), false, true, '')))[1]::text
    FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1"
}
trap 'pg dropdb -U wallet --if-exists --force "$COPY" >/dev/null 2>&1 || true' EXIT

start=$SECONDS
pg pg_dump -U wallet -d wallet --format=custom >"$BACKUP"
echo "backup: $(wc -c <"$BACKUP" | tr -d ' ') bytes in $((SECONDS - start))s"

start=$SECONDS
pg dropdb -U wallet --if-exists --force "$COPY"
pg createdb -U wallet "$COPY"
pg pg_restore -U wallet -d "$COPY" --exit-on-error <"$BACKUP"
echo "restore: $((SECONDS - start))s"

diff <(counts wallet) <(counts "$COPY") || { echo "rows differ between the database and its copy" >&2; exit 1; }
echo "rows: the same in every table"

(cd "$ROOT/wallet" && WALLET_DATABASE_URL="postgres://wallet:wallet@localhost:5434/$COPY?sslmode=disable" go run ./cmd/reports balance-check)
echo "ok"

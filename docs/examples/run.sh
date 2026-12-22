#!/usr/bin/env bash
# Runs every example and the Postman collection against `PKI_MODE=off make up`, starting the wallet's API and worker for
# the run. This is `make examples`, and what CI runs.
cd "$(dirname "$0")"
source lib.sh

BIN="$(mktemp -d)"
pids=()
stop() {
  if ((${#pids[@]})); then kill "${pids[@]}" 2>/dev/null || true; fi
  rm -rf "$BIN"
}
trap stop EXIT

command -v grpcurl >/dev/null || {
  GOBIN="$BIN" go install github.com/fullstorydev/grpcurl/cmd/grpcurl@v1.9.3
  export PATH="$BIN:$PATH"
}
(cd "$ROOT/wallet" && go build -o "$BIN/api" ./cmd/api && go build -o "$BIN/worker" ./cmd/worker)
"$BIN/api" >"$BIN/api.log" 2>&1 &
pids+=($!)
listening() { curl -s -o /dev/null "$API/api/v2/cob"; }
until_true 30 listening || { cat "$BIN/api.log"; exit 1; }
"$BIN/worker" >"$BIN/worker.log" 2>&1 &
pids+=($!)

for example in [0-9]*.sh; do
  echo "==> $example"
  ./"$example" >"$BIN/out.log" 2>&1 || {
    cat "$BIN/out.log"
    tail -n 20 "$BIN/api.log" "$BIN/worker.log"
    exit 1
  }
done

echo "==> api-pix.postman_collection.json"
npx --yes newman@6.2.1 run api-pix.postman_collection.json --env-var "api=$API" --env-var "account=$ANA" --env-var "key=$ANA_KEY"

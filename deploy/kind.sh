#!/usr/bin/env bash
# Runs the wallet and the mocks on a local Kubernetes cluster (kind) and checks it under failure: payments arrive while
# the API and worker pods are killed, and every one must be credited once. Needs docker, kind and kubectl.
#
#   ./deploy/kind.sh          # create, deploy, check
#   ./deploy/kind.sh down     # delete the cluster
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CLUSTER="${CLUSTER:-pixfake}"
k() { kubectl --context "kind-$CLUSTER" -n pixfake "$@"; }

if [ "${1:-}" = down ]; then
  kind delete cluster --name "$CLUSTER"
  exit 0
fi

for image in wallet:wallet dict:mock/dict spi:mock/spi; do
  docker build -q -t "pixfake-${image%%:*}" "$ROOT/${image#*:}" >/dev/null
done
# KIND_NODE_IMAGE picks another node image, such as one already on the machine
kind get clusters | grep -qx "$CLUSTER" || kind create cluster --name "$CLUSTER" --wait 120s ${KIND_NODE_IMAGE:+--image "$KIND_NODE_IMAGE"}
kind load docker-image --name "$CLUSTER" pixfake-wallet pixfake-dict pixfake-spi
kubectl --context "kind-$CLUSTER" apply -k "$ROOT/deploy/k8s/local"
k rollout restart deploy >/dev/null
for d in dict spi wallet-api wallet-worker; do k rollout status deploy/"$d" --timeout=240s; done

sql() { k exec -i postgres-wallet-0 -- psql -U wallet -d wallet -Atc "$1"; }
received() { sql "SELECT count(*), coalesce(sum(amount_cents), 0) FROM payments WHERE direction = 'INBOUND' AND status = 'SETTLED'"; }

port="${PORT:-19181}"
k port-forward svc/spi "$port:9081" >/dev/null &
forward=$!
trap 'kill $forward 2>/dev/null || true' EXIT
for _ in $(seq 30); do curl -fs "localhost:$port/healthz" >/dev/null && break; sleep 1; done

IFS='|' read -r count_before cents_before <<<"$(received)"
echo "==> 30 payments from another bank, killing the wallet's pods on the way"
for i in $(seq 30); do
  curl -fsS -X POST "localhost:$port/mock/inbound/payments" -H 'Content-Type: application/json' \
    -d '{"from":"99000002","to":"99000001","to_account":"00123456","amount":"1.00","key":"ana.souza@example.com"}' >/dev/null
  case $i in
    5) k delete pod -l app=wallet-worker --wait=false ;;
    12) k delete pod "$(k get pod -l app=wallet-api -o name | head -1 | cut -d/ -f2)" --wait=false ;;
    20) k delete pod -l app=wallet-worker --wait=false ;;
  esac
  sleep 0.3
done

for _ in $(seq 90); do
  IFS='|' read -r count cents <<<"$(received)"
  [ $((count - count_before)) -ge 30 ] && break
  sleep 2
done
echo "received $((count - count_before)) payments, $((cents - cents_before)) cents"
[ $((count - count_before)) -eq 30 ] && [ $((cents - cents_before)) -eq 3000 ]
echo "==> the books add up"
k exec deploy/wallet-api -- reports balance-check
for d in wallet-api wallet-worker; do k rollout status deploy/"$d" --timeout=120s; done
echo "ok"

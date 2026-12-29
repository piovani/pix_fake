#!/usr/bin/env bash
# Issues the certificates of the wallet's own servers (phase 8), from the simulated PKI of make pki, and leaves them in
# .pki/ (git-ignored). It does nothing for what exists, so it can run before every start.
#   wallet-api-server   the server certificate of the gRPC API and the API Pix: a qrc certificate for the host wallet-h
#   operator-simulator  the client certificate of the simulator and of the e2e suite: allowed on every account
#   customer-<name>     the client certificate of one seeded customer: it acts only as that customer
# Each client certificate also has <name>-chain.pem, the certificate with the intermediate behind it, ready to present.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PKI_DIR="${PKI_DIR:-$ROOT/.pki}"
STA_ENV="${STA_ENV:-t}"
WALLET_ISPB="${WALLET_ISPB:-99000001}"
# name:customer id:legal name, the ids of wallet/internal/seed
CUSTOMERS="${PKI_CUSTOMERS:-ana:0a1b2c3d-0001-4000-8000-000000000001:Ana_Souza bruno:0a1b2c3d-0002-4000-8000-000000000002:Bruno_Lima padaria:0a1b2c3d-0003-4000-8000-000000000003:Padaria_Bom_Pao eduarda:0a1b2c3d-0005-4000-8000-000000000005:Eduarda_Nunes}"
if [ ! -f "$PKI_DIR/root.pem" ]; then
  echo "pki-wallet: $PKI_DIR/root.pem is missing: run make pki first" >&2
  exit 1
fi
BIN="$(mktemp -d)"
trap 'rm -rf "$BIN"' EXIT
(cd "$ROOT/pki" && go build -o "$BIN/pki" .)
pki() { "$BIN/pki" "$@" --dir "$PKI_DIR" >/dev/null; }
chain() { cat "$PKI_DIR/certs/$1.pem" "$PKI_DIR/intermediate.pem" >"$PKI_DIR/$1-chain.pem"; }
host="wallet"
if [ "$STA_ENV" = "t" ]; then host="wallet-h"; fi
if [ ! -f "$PKI_DIR/certs/wallet-api-server.pem" ]; then
  pki issue --name wallet-api-server --type qrc --ispb "$WALLET_ISPB" --env "$STA_ENV" --host "$host"
fi
chain wallet-api-server
if [ ! -f "$PKI_DIR/certs/operator-simulator.pem" ]; then
  pki issue --name operator-simulator --type cli --ispb "$WALLET_ISPB" --env "$STA_ENV" --legal-name "Simulator" --principal urn:pixfake:operator:simulator
fi
chain operator-simulator
for entry in $CUSTOMERS; do
  IFS=: read -r name id legal <<<"$entry"
  if [ ! -f "$PKI_DIR/certs/customer-$name.pem" ]; then
    pki issue --name "customer-$name" --type cli --ispb "$WALLET_ISPB" --env "$STA_ENV" --legal-name "${legal//_/ }" --principal "urn:pixfake:customer:$id"
  fi
  chain "customer-$name"
done
echo "pki-wallet: the server certificate, the operator and $(echo "$CUSTOMERS" | wc -w | tr -d ' ') customers in $PKI_DIR"

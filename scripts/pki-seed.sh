#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PKI_DIR="${PKI_DIR:-$ROOT/.pki}"
STA_URL="${STA_URL:-http://localhost:8082}"
STA_TOKEN="${STA_TOKEN:-dev-proponent}"
STA_ENV="${STA_ENV:-t}"
ALLOWED_RANGES="${PKI_ALLOWED_RANGES:-127.0.0.1 ::1 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16}"
PARTICIPANTS="${PKI_PARTICIPANTS:-99000001:wallet:Wallet 99000002:alfa:Banco_Alfa 99000003:beta:Banco_Beta}"

if [ ! -f "$PKI_DIR/root.pem" ]; then
  echo "pki-seed: $PKI_DIR/root.pem is missing: run make pki first" >&2
  exit 1
fi

BIN="$(mktemp -d)"
trap 'rm -rf "$BIN"' EXIT
(cd "$ROOT/pki" && go build -o "$BIN/pki" .)
pki() { "$BIN/pki" "$@" --dir "$PKI_DIR" >/dev/null; }

host_suffix=""
if [ "$STA_ENV" = "t" ]; then host_suffix="-h"; fi

for svc in dict spi sta; do
  if [ ! -f "$PKI_DIR/certs/$svc-server.pem" ]; then
    pki issue --name "$svc-server" --type bc-channel --ispb 00038166 --env "$STA_ENV" --host "$svc$host_suffix"
  fi
  cat "$PKI_DIR/certs/$svc-server.pem" "$PKI_DIR/intermediate.pem" >"$PKI_DIR/$svc-server-chain.pem"
  chmod 644 "$PKI_DIR/keys/$svc-server.key"
done

upload() {
  local code="$1" file="$2" out status
  out="$(mktemp)"
  status="$(curl -s -o "$out" -w '%{http_code}' -X POST --data-binary "@$file" "$STA_URL/api/v1/sta/files/$code")"
  if [ "$status" = "200" ] || { [ "$status" = "422" ] && grep -q 'duplicate' "$out"; }; then
    rm -f "$out"
    return 0
  fi
  echo "pki-seed: the STA refused $file as $code ($status): $(cat "$out")" >&2
  rm -f "$out"
  return 1
}

# the simulated Bacen signs what the SPI delivers
if [ ! -f "$PKI_DIR/certs/bc-sign.pem" ]; then
  pki issue --name bc-sign --type bc-sign --ispb 00038166 --env "$STA_ENV" --legal-name "Banco Central"
fi
upload CPIA "$PKI_DIR/certs/bc-sign.pem"
chmod 644 "$PKI_DIR/keys/bc-sign.key"
# the one the Bacen will change to: published with the current one, used only for the share the mocks are told
if [ ! -f "$PKI_DIR/certs/bc-sign-next.pem" ]; then
  pki issue --name bc-sign-next --type bc-sign --ispb 00038166 --env "$STA_ENV" --legal-name "Banco Central"
fi
upload CPIA "$PKI_DIR/certs/bc-sign-next.pem"
chmod 644 "$PKI_DIR/keys/bc-sign-next.key"

for entry in $PARTICIPANTS; do
  IFS=: read -r ispb name legal <<<"$entry"
  for pair in "pic:CPIC" "pia:CPIA"; do
    type="${pair%%:*}" code="${pair##*:}"
    if [ ! -f "$PKI_DIR/certs/$name-$type.pem" ]; then
      pki issue --name "$name-$type" --type "$type" --ispb "$ispb" --sisbacen 1 --env "$STA_ENV" --legal-name "${legal//_/ }"
    fi
    upload "$code" "$PKI_DIR/certs/$name-$type.pem"
  done
  # mock/spi signs for the simulated banks, from inside its container
  if [ "$name" != "wallet" ]; then chmod 644 "$PKI_DIR/keys/$name-pia.key"; fi
  for range in $ALLOWED_RANGES; do
    # a range already registered is a 409
    status="$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $STA_TOKEN" -H 'Content-Type: application/json' \
      -d "{\"ip\":\"$range\"}" "$STA_URL/spbweb/api/v1/participants/$ispb/ips")"
    case "$status" in
      2??|409) ;;
      *) echo "pki-seed: the STA refused the range $range of $ispb ($status)" >&2; exit 1 ;;
    esac
  done
done

# QR code sites (CERTQRC, one host each) and the certificates that sign the payloads served there
for site in "spi-qr:99000002:spi" "wallet-qr:99000001:wallet"; do
  IFS=: read -r name ispb host <<<"$site"
  if [ ! -f "$PKI_DIR/certs/$name.pem" ]; then
    pki issue --name "$name" --type qrc --ispb "$ispb" --sisbacen 1 --env "$STA_ENV" --host "$host$host_suffix"
  fi
  upload CQRC "$PKI_DIR/certs/$name.pem"
  cat "$PKI_DIR/certs/$name.pem" "$PKI_DIR/intermediate.pem" >"$PKI_DIR/$name-chain.pem"
  chmod 644 "$PKI_DIR/keys/$name.key"
done
for signer in wallet:99000001 alfa:99000002 beta:99000003 gama:99000004; do
  IFS=: read -r name ispb <<<"$signer"
  if [ ! -f "$PKI_DIR/certs/$name-jws.pem" ]; then
    pki issue --name "$name-jws" --type jws --ispb "$ispb" --sisbacen 1 --env "$STA_ENV" --legal-name "PSP $name"
  fi
  cat "$PKI_DIR/certs/$name-jws.pem" "$PKI_DIR/intermediate.pem" "$PKI_DIR/root.pem" >"$PKI_DIR/$name-jws-chain.pem"
  chmod 644 "$PKI_DIR/keys/$name-jws.key"
done

echo "pki-seed: server certificates for dict, spi and sta; CPIC and CPIA of $(echo "$PARTICIPANTS" | wc -w | tr -d ' ') participants uploaded to $STA_URL"

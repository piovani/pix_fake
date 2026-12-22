# Shared by the examples; source it. Needs curl, jq and grpcurl, the mocks without mTLS (PKI_MODE=off make up) and the
# wallet's API and worker (run.sh starts them).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
GRPC="${WALLET_GRPC:-localhost:9090}"
API="${WALLET_API:-http://localhost:9091}"
DICT="${DICT_URL:-http://localhost:8080}"
SPI="${SPI_URL:-http://localhost:8081}"

# the wallet's test accounts and a payee at Banco Alfa, all from the seeds
ANA=0a1b2c3d-0001-4000-8000-000000000001
ANA_ACCOUNT=00123456
ANA_CPF=52998224725
ANA_KEY=ana.souza@example.com
BRUNO_PHONE=+5511999990002
CARLOS_PHONE=+5521999990003

# wallet SERVICE METHOD JSON calls the wallet over gRPC and prints the answer
wallet() {
  grpcurl -plaintext -import-path "$ROOT/wallet/api/proto" -proto "wallet/v1/$(echo "${1%Service}" | tr '[:upper:]' '[:lower:]').proto" \
    -d "$3" "$GRPC" "wallet.v1.$1/$2"
}

# pix METHOD PATH [JSON] calls the wallet's API Pix as Ana
pix() {
  curl -fsS -X "$1" "$API/api/v2$2" -H "X-Account-Id: $ANA" ${3:+-H 'Content-Type: application/json' -d "$3"}
}

# until_true SECONDS COMMAND... repeats the command until it succeeds
until_true() {
  local deadline=$((SECONDS + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    if ((SECONDS >= deadline)); then
      echo "gave up waiting for: $*" >&2
      return 1
    fi
    sleep 0.5
  done
}

settled() { wallet PaymentService GetPayment "{\"payment_id\":\"$1\"}" | jq -e '.payment.status == "PAYMENT_STATUS_SETTLED"'; }

# pay KEY CENTS resolves the key and pays it from Ana's account; prints the payment once settled
pay() {
  local resolution id
  resolution=$(wallet PaymentService ResolveKey "{\"account_id\":\"$ANA\",\"key\":\"$1\"}" | jq -er .resolutionId)
  id=$(wallet PaymentService CreatePayment "{\"resolution_id\":\"$resolution\",\"amount_cents\":$2,\"acknowledge_risk\":true}" | jq -er .payment.id)
  until_true 40 settled "$id"
  wallet PaymentService GetPayment "{\"payment_id\":\"$id\"}" | jq .payment
}

# bank_pays AMOUNT EXTRA has Banco Alfa pay Ana; EXTRA are more fields of the request. Prints the EndToEndId.
bank_pays() {
  curl -fsS -X POST "$SPI/mock/inbound/payments" \
    -d "{\"from\":\"99000002\",\"to\":\"99000001\",\"to_account\":\"$ANA_ACCOUNT\",\"amount\":\"$1\"${2:+,$2}}" | jq -er .end_to_end_id
}

# received E2E prints the wallet's payment of a Pix that arrived, once it is there and settled
received() {
  wallet PaymentService ListPayments "{\"account_id\":\"$ANA\",\"page_size\":20}" |
    jq -e --arg e "$1" '.payments[] | select(.endToEndId == $e and .status == "PAYMENT_STATUS_SETTLED")'
}

uuid() { uuidgen | tr '[:upper:]' '[:lower:]'; }

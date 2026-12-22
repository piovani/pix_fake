#!/usr/bin/env bash
# Integration guide, section 7: a static code, and a charge made through the API Pix that another bank pays.
source "$(dirname "$0")/lib.sh"

wallet PaymentService CreateStaticQRCode "{\"account_id\":\"$ANA\",\"key\":\"$ANA_KEY\",\"amount_cents\":310,\"tx_id\":\"venda42\"}" |
  jq -e '.payload | startswith("000201")'

txid="example$(uuid | tr -d -)"
txid=${txid:0:32}
pix PUT "/cob/$txid" "{\"calendario\":{\"expiracao\":3600},\"valor\":{\"original\":\"12.00\"},\"chave\":\"$ANA_KEY\"}" | jq -e '.status == "ATIVA"'
bank_pays 12.00 "\"key\":\"$ANA_KEY\",\"initiation\":\"QRDN\",\"tx_id\":\"$txid\""
concluded() { pix GET "/cob/$txid" | jq -e '.status == "CONCLUIDA"'; }
until_true 40 concluded

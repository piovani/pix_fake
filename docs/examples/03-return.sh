#!/usr/bin/env bash
# Integration guide, section 3: return a payment.
source "$(dirname "$0")/lib.sh"

e2e=$(bank_pays 5.00 "\"key\":\"$ANA_KEY\"")
until_true 40 received "$e2e"
id=$(received "$e2e" | jq -er .id)
back=$(wallet PaymentService ReturnPayment "{\"payment_id\":\"$id\",\"amount_cents\":500,\"request_id\":\"$(uuid)\"}" | jq -er .payment.id)
until_true 40 settled "$back"

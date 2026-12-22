#!/usr/bin/env bash
# Integration guide, section 2: receive a payment.
source "$(dirname "$0")/lib.sh"

e2e=$(bank_pays 10.50 "\"key\":\"$ANA_KEY\"")
until_true 40 received "$e2e"
received "$e2e" | jq -e '.amountCents == "1050"'

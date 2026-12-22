#!/usr/bin/env bash
# Integration guide, section 4: a payment between two customers of the wallet, with no SPI.
source "$(dirname "$0")/lib.sh"

pay "$BRUNO_PHONE" 120 | jq -e '.type == "PAYMENT_TYPE_BOOK_TRANSFER"'

#!/usr/bin/env bash
# Integration guide, section 6: contest a payment (MED), then give the contest up.
source "$(dirname "$0")/lib.sh"

payment=$(pay "$CARLOS_PHONE" 300)
e2e=$(jq -er .endToEndId <<<"$payment")
# the DICT takes a report only on a transaction the SPI has told it of
known() { curl -fsS "$DICT/mock/transactions" | grep -q "$e2e"; }
until_true 40 known

contest=$(wallet ContestService ContestPayment "{\"payment_id\":\"$(jq -er .id <<<"$payment")\",\"situation\":\"CONTEST_SITUATION_SCAM\",\"details\":\"example\",\"request_id\":\"$(uuid)\"}" | jq -er .contest.id)
wallet ContestService CancelContest "{\"contest_id\":\"$contest\"}" | jq -e '.contest.status == "CONTEST_STATUS_CANCELLED"'

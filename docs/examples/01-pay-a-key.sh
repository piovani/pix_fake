#!/usr/bin/env bash
# Integration guide, section 1: pay a key of another bank.
source "$(dirname "$0")/lib.sh"

# what the wallet asks the DICT before showing the payee
curl -fsS "$DICT/api/v2/entries/$CARLOS_PHONE" -H 'X-Participant-ISPB: 99000001' -H 'PI-RequestingParticipant: 99000001' \
  -H "PI-PayerId: $ANA_CPF" -H "PI-EndToEndId: E99000001$(date -u +%Y%m%d%H%M)example0001" | grep -q '<Key>'

pay "$CARLOS_PHONE" 2590 | jq -e '.counterparty.participant == "99000002"'

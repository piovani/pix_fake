#!/usr/bin/env sh
# Print a raw DICT response. Use the seeded Carlos or Eduardo CPF.
set -eu
case "${1:-}" in
  "") key=39053344705 ;;
  --closed) key=24681357928 ;;
  *) echo "usage: sh lookup.sh [--closed]" >&2; exit 2 ;;
esac
e2e="E99000001$(date -u +%Y%m%d%H%M)$(printf '%011d' "$$")"
curl -fsS --noproxy '*' --max-time 10 "http://127.0.0.1:8080/api/v2/entries/$key" \
  -H 'X-Participant-ISPB: 99000001' \
  -H 'PI-RequestingParticipant: 99000001' \
  -H 'PI-PayerId: 52998224725' \
  -H "PI-EndToEndId: $e2e"

#!/usr/bin/env bash
# usage: compare.sh <baseline dir> <run dir>
# Fails when the p95 of a script is more than LOAD_TOLERANCE percent (50) above the baseline's.
set -euo pipefail
tolerance="${LOAD_TOLERANCE:-50}"
rc=0
for base in "$1"/*.json; do
  name="$(basename "$base" .json)"
  was="$(jq -r .p95Ms "$base")"
  now="$(jq -r .p95Ms "$2/$name.json")"
  verdict=ok
  jq -en --argjson was "$was" --argjson now "$now" --argjson t "$tolerance" '$now <= $was * (1 + $t / 100)' >/dev/null ||
    { verdict=SLOWER; rc=1; }
  echo "$name: p95 $now ms, baseline $was ms, tolerance $tolerance%: $verdict"
done
exit $rc

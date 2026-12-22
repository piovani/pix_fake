#!/usr/bin/env bash
# Runs every fuzz test of every module, one at a time, for FUZZTIME each. New inputs that fail are written by Go under
# testdata/fuzz of the package: commit them with the fix.
set -euo pipefail
cd "$(dirname "$0")/.."
FUZZTIME="${FUZZTIME:-20s}"
failed=0
for mod in $(find . -name go.mod -not -path './.*' | xargs -n1 dirname | sort); do
  for file in $(cd "$mod" && grep -rl --include='*_test.go' '^func Fuzz' . | xargs -n1 dirname | sort -u); do
    for name in $(grep -ho '^func Fuzz[A-Za-z0-9_]*' "$mod/$file"/*_test.go | awk '{print $2}'); do
      echo "==> $mod $file $name"
      (cd "$mod" && go test -run '^$' -fuzz "^$name\$" -fuzztime "$FUZZTIME" -fuzzminimizetime 200x "$file") || failed=1
    done
  done
done
exit "$failed"

#!/usr/bin/env bash
# Verify the custom CEL checks and object exceptions with the consumer config.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

check_fixture() {
  local check="$1" control="$2" expected="$3" expected_object="${4:-}"
  local fixture="tests/kube-linter/fixtures/$check-$control.yaml" status=0
  local output matches total
  output=$(env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run \
    golang.stackrox.io/kube-linter/cmd/kube-linter@v0.8.3 lint \
    --config .kube-linter.yaml --fail-if-no-objects-found --format plain "$fixture" 2>&1) || status=$?
  matches=$(printf '%s\n' "$output" | grep -Fc "(check: $check," || true)
  total=$(printf '%s\n' "$output" | grep -Fc '(check: ' || true)
  if [ "$status" -ne "$expected" ] || [ "$matches" -ne "$expected" ] || \
     [ "$total" -ne "$expected" ] || [[ "$output" == *"no valid objects found"* ]] || \
     [[ "$output" != *"$expected_object"* ]]; then
    printf 'FAIL %s %s: exit=%s, check findings=%s, all findings=%s\n%s\n' \
      "$check" "$control" "$status" "$matches" "$total" "$output" >&2
    exit 1
  fi
  printf 'PASS %s %s\n' "$check" "$control"
}

for check in no-system-group-binding sa-subject-namespace sa-subject-exists; do
  check_fixture "$check" positive 1
  check_fixture "$check" negative 0
done
check_fixture sa-subject-exists name-mismatch 1
check_fixture use-namespace object-exception 1 '/unannotated-service /v1, Kind=Service)'

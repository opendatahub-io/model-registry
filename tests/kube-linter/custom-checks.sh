#!/usr/bin/env bash
# Verify the actual consumer config with one failing and one clean control per CEL check.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

for check in no-system-group-binding sa-subject-namespace sa-subject-exists; do
  for control in positive negative; do
    fixture="tests/kube-linter/fixtures/$check-$control.yaml"
    status=0
    output=$(env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run \
      golang.stackrox.io/kube-linter/cmd/kube-linter@v0.8.3 lint \
      --config .kube-linter.yaml --fail-if-no-objects-found --format plain "$fixture" 2>&1) || status=$?
    matches=$(printf '%s\n' "$output" | grep -c "check: $check" || true)
    total=$(printf '%s\n' "$output" | grep -c 'check: ' || true)
    if [ "$control" = positive ]; then expected=1; else expected=0; fi
    if [ "$status" -ne "$expected" ] || [ "$matches" -ne "$expected" ] || \
       [ "$total" -ne "$expected" ] || [[ "$output" == *"no valid objects found"* ]]; then
      printf 'FAIL %s %s: exit=%s, expected check=%s, all findings=%s\n%s\n' \
        "$check" "$control" "$status" "$matches" "$total" "$output" >&2
      exit 1
    fi
    printf 'PASS %s %s\n' "$check" "$control"
  done
done

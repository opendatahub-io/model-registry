#!/usr/bin/env bash
# Generic single-profile manifest lint engine for kube-linter.
#
# usage: lint-manifests.sh <profile> <entry-file> <renderer-module> [renderer args...]
#
# One invocation lints exactly one profile: the renderer's manifest output
# streams through a module-pinned yq filter into kube-linter's stdin, so
# rendered manifests never touch disk. The filter drops null documents —
# the comment-only or empty renders Helm emits for conditional templates —
# which kube-linter v0.8.3 would otherwise report as failed-to-load-object
# operational errors; a render that filters to nothing still fails below
# as producing no objects. The filter runs with --header-preprocess=false:
# yq's default slurps a leading comment-only document into the first real
# document's header, leaving the filter nothing to drop on exactly the
# leading case (verified against pinned yq v4.54.3). Temporary output
# includes a plain-text report for display and a SARIF report to distinguish
# lint findings from tool failures. Both are deleted on exit.
# Renderer and filter stderr is never printed — Helm and Kustomize
# diagnostics can quote chart values — a render failure reports a line
# count only.
#
# Pin GOTOOLCHAIN=auto for the tool invocations so Go can switch toolchains
# when a pinned module requires it.
#
# The profile registry (lint-manifests.mk) defines one make target per
# profile and calls this engine; the engine itself never changes when
# profiles change. Run from any directory.
set -euo pipefail

config=".kube-linter.yaml"
kube_linter_version="v0.8.3" # v0.8.3
yq_version="v4.54.3" # null-document filter, module-pinned

die() {
  printf 'kube-linter: ERROR: %s\n' "$1"
  exit 1
}

case "${KUBE_LINTER_FAIL_ON_FINDINGS-true}" in
  true) findings_level=ERROR ;;
  false) findings_level=WARNING ;;
  *) die "KUBE_LINTER_FAIL_ON_FINDINGS must be 'true' or 'false'" ;;
esac

cd "$(dirname "${BASH_SOURCE[0]}")/.." || die "cannot enter the repository root"
[ -f "$config" ] || die "lint configuration file is missing"
command -v go >/dev/null || die "Go is required"
command -v jq >/dev/null || die "jq is required"

[ "$#" -ge 3 ] || die "usage: lint-manifests.sh <profile> <entry-file> <renderer-module> [renderer args...]"
profile="$1"
entry="$2"
shift 2
profile_name_re='^[a-z0-9][a-z0-9_-]*(/[a-z0-9][a-z0-9_-]*)*$'
[[ "$profile" =~ $profile_name_re ]] || die "invalid lint profile name"
[ -f "$entry" ] ||
  die "profile $profile entry file does not exist ($entry)"

text="$(mktemp "${TMPDIR:-/tmp}/kube-linter.XXXXXX")" || die "cannot create temporary report"
report="$(mktemp "${TMPDIR:-/tmp}/kube-linter.XXXXXX")" || die "cannot create temporary report"
render_err="$(mktemp "${TMPDIR:-/tmp}/kube-linter.XXXXXX")" || die "cannot create temporary report"
lint_err="$(mktemp "${TMPDIR:-/tmp}/kube-linter.XXXXXX")" || die "cannot create temporary report"
trap 'rm -f -- "$text" "$report" "$render_err" "$lint_err" 2>/dev/null || printf "%s\n" "kube-linter: WARNING: report cleanup failed"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

tool_log() {
  # Prefix tool text and neutralize legacy Actions command syntax.
  sed 's/[[:cntrl:]]/ /g; s/##\[/# #[/g; s/^/kube-linter:   /' "$1"
}

# Renderer and filter stderr is private evidence: Helm `required` and
# failed-render messages can quote chart values, so it is never printed —
# only counted.
suppressed_summary() { # <label> <file>
  [ -s "$2" ] || return 0
  printf 'kube-linter: %s diagnostics suppressed (%s line(s); may contain values)\n' \
    "$1" "$(wc -l < "$2" | tr -d '[:space:]')"
}

# Render, filter, and lint as one stream. The renderer and the filter
# share a pipefail subshell: together they are the render stage, so
# PIPESTATUS still carries exactly (render, lint) and the verified stream
# semantics survive — a renderer that dies mid-render fails the profile
# even when the linter reports clean findings for the partial stream, a
# SIGPIPE cascade from an early-exiting linter defers to the linter's
# failure, and a filter death on malformed render output fails the render
# stage too.
set +e
( set -o pipefail
  env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run "$@" |
    env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run "github.com/mikefarah/yq/v4@$yq_version" \
      eval --header-preprocess=false 'select(. != null)' -
) 2> "$render_err" |
  env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run "golang.stackrox.io/kube-linter/cmd/kube-linter@$kube_linter_version" lint \
    --config "$config" --fail-if-no-objects-found --fail-on-invalid-resource \
    --format plain --output "$text" --format sarif --output "$report" - \
    > "$lint_err" 2>&1
statuses=("${PIPESTATUS[@]}")
set -e
render_status="${statuses[0]}"
lint_status="${statuses[1]}"

if [ "$render_status" -ne 0 ]; then
  # A renderer killed by SIGPIPE means the linter exited before draining
  # stdin — usually a configuration error, whose failure is the root
  # cause: fall through to the linter classification below, which fails
  # closed. Any other renderer failure fails here, whatever the linter
  # said about the partial stream.
  if [ "$lint_status" -eq 0 ] ||
    { [ "$render_status" -ne 141 ] && ! grep -q 'signal: broken pipe' "$render_err"; }; then
    printf 'kube-linter: ERROR [%s] render failed (exit %s, %s)\n' "$profile" "$render_status" "$entry"
    suppressed_summary renderer "$render_err"
    exit 1
  fi
fi

if grep -q '^Error: no valid objects found$' "$lint_err"; then
  printf 'kube-linter: ERROR [%s] render produced no objects (%s)\n' "$profile" "$entry"
  tool_log "$lint_err"
  exit 1
fi

status="$lint_status"
if [ ! -s "$text" ] || ! IFS=$'\t' read -r summary operational count < <(jq -ers '
  select(length == 1) | .[0]
  | select(.version == "2.1.0" and (.runs | type == "array" and length == 1))
  | .runs[0]
  | select((.tool.driver.rules | type == "array" and length > 0)
      and all(.tool.driver.rules[]; .id | type == "string" and length > 0)
      and (.invocations[0].executionSuccessful | type == "boolean")
      and (.results == null or (.results | type == "array")))
  | (.tool.driver.rules | map(.id)) as $rules
  | (.results // []) as $results
  | select(all($results[]; (.message.text | type == "string")
      and (.ruleId as $id | $id == "failed-to-load-object" or ($rules | index($id) != null))))
  | [.invocations[0].executionSuccessful,
     ([$results[] | select(.ruleId == "failed-to-load-object" or
         (.message.text | startswith("error evaluating CEL check expression:")
                        or startswith("error while processing resource:")))] | length),
     ($results | length)] | @tsv
' "$report" 2>/dev/null); then
  printf 'kube-linter: ERROR [%s] missing or invalid lint report (%s)\n' "$profile" "$entry"
  tool_log "$text"
  tool_log "$lint_err"
  exit 1
fi

# go run can return 1 for both findings and tool failures. Check stderr
# against the messages expected from pinned kube-linter v0.8.3 — and from
# the go command itself: when a pinned module needs a newer toolchain,
# GOTOOLCHAIN=auto prints `go: <module> requires go >= <v>; switching to
# go<v>` to stderr before exec'ing the switch. Informational, not a
# failure.
known=true
if ! awk -v status="$status" -v count="$count" '
  !NF || /^go: downloading / || /^go: toolchain / ||
    /^go: .* requires go >= .*; switching to go/ ||
    /^Wrote (plain|sarif) output to / { next }
  /^Flag --fail-on-invalid-resource has been deprecated, Use \047schema-validation\047 builtin check or kubeconform template for better schema validation\.$/ { next }
  /^Error: found [0-9]+ lint errors?$/ && status == 1 && $3 == count && count > 0 { next }
  /^exit status 1$/ && status == 1 && count > 0 { next }
  { bad=1 }
  END { exit bad }
' "$lint_err"; then
  known=false
  tool_log "$lint_err"
fi

case "$known:$status:$summary:$operational:$count" in
  true:0:true:0:0)
    printf 'kube-linter: [%s] clean (%s)\n' "$profile" "$entry"
    ;;
  true:1:false:0:[1-9]*)
    printf 'kube-linter: %s [%s] %s finding(s) (%s)\n' "$findings_level" "$profile" "$count" "$entry"
    ;;
  *)
    # The text report can hold the diagnostic that explains the failure
    # (a failed-to-load-object finding arrives as a text finding with a
    # failing exit): never exit this branch without it.
    printf 'kube-linter: ERROR [%s] lint could not complete (%s, exit %s)\n' "$profile" "$entry" "$status"
    tool_log "$text"
    exit 1
    ;;
esac
tool_log "$text"

if [ "$findings_level" = ERROR ] && [ "$status" -eq 1 ]; then
  exit 1
fi
exit 0

#!/usr/bin/env bash
# Prove the profile exceptions do not suppress checks in other profiles.
set -euo pipefail
umask 077
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
scratch="$(mktemp -d "${TMPDIR:-/tmp}/kube-linter-profiles.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
proposal="$repo_root"
mkdir -p "$scratch/scripts"
cp "$proposal/Makefile" "$scratch/Makefile"
cp "$proposal/scripts/lint-manifests.mk" "$proposal/scripts/lint-manifests.sh" "$scratch/scripts/"
env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run github.com/mikefarah/yq/v4@v4.54.3 eval -o=json . "$proposal/.kube-linter.yaml" | jq '.checks.include = ["use-namespace", "read-secret-from-env-var", "privileged-container"]' > "$scratch/.kube-linter.yaml"
for root in manifests/kustomize/overlays/db manifests/kustomize/options/catalog/base manifests/kustomize/options/controller/overlays/base; do
  mkdir -p "$scratch/$root"
  cat > "$scratch/$root/kustomization.yaml" <<'YAML'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- service.yaml
- deployment.yaml
YAML
  cat > "$scratch/$root/service.yaml" <<'YAML'
apiVersion: v1
kind: Service
metadata:
  name: test-service
spec:
  ports:
  - port: 8080
YAML
  cat > "$scratch/$root/deployment.yaml" <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: catalog
spec:
  selector:
    matchLabels:
      app: catalog
  template:
    metadata:
      labels:
        app: catalog
    spec:
      containers:
      - name: catalog
        image: example.invalid/catalog:v1
        env:
        - name: CREDENTIAL
          valueFrom:
            secretKeyRef:
              name: credentials
              key: password
YAML
done
cd "$scratch" || exit 1
check_profile() {
  local profile="$1" expected_status="$2" expected_namespace="$3" expected_secret="$4" expected_privileged="$5" status=0 namespaces secrets privileged
  KUBE_LINTER_FAIL_ON_FINDINGS=true make "lint-manifests/$profile" > "$scratch/$profile.log" 2>&1 || status=$?
  namespaces=$(grep -c 'check: use-namespace' "$scratch/$profile.log" || true)
  secrets=$(grep -c 'check: read-secret-from-env-var' "$scratch/$profile.log" || true)
  privileged=$(grep -c 'check: privileged-container' "$scratch/$profile.log" || true)
  if [ "$status" = "$expected_status" ] && [ "$namespaces" = "$expected_namespace" ] && [ "$secrets" = "$expected_secret" ] && [ "$privileged" = "$expected_privileged" ]; then
    printf 'PASS profile-exceptions/%s: namespace=%s secret=%s privileged=%s exit=%s\n' "$profile" "$namespaces" "$secrets" "$privileged" "$status"
  else
    printf 'FAIL profile-exceptions/%s: namespace=%s secret=%s privileged=%s exit=%s\n' "$profile" "$namespaces" "$secrets" "$privileged" "$status" >&2
    exit 1
  fi
}
check_profile registry-db 2 0 1 0
check_profile catalog-base 0 0 0 0
check_profile controller-base 2 2 1 0

# Adding a profile exclusion must not override pre-existing global exclusions.
printf '        securityContext:\n          privileged: true\n' >> \
  "$scratch/manifests/kustomize/overlays/db/deployment.yaml"
check_profile registry-db 2 0 1 1
jq '.checks.exclude = ["privileged-container"]' "$scratch/.kube-linter.yaml" > "$scratch/config.json"
mv "$scratch/config.json" "$scratch/.kube-linter.yaml"
check_profile registry-db 2 0 1 0

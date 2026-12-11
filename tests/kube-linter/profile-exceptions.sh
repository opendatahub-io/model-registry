#!/usr/bin/env bash
# Prove profile exceptions stay scoped and preserve configured exclusions.
set -euo pipefail
umask 077
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
scratch="$(mktemp -d "${TMPDIR:-/tmp}/kube-linter-profiles.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p "$scratch/scripts"
cp "$repo_root/Makefile" "$scratch/Makefile"
cp "$repo_root/scripts/lint-manifests.mk" "$repo_root/scripts/lint-manifests.sh" "$scratch/scripts/"
env GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run github.com/mikefarah/yq/v4@v4.54.3 eval -o=json . "$repo_root/.kube-linter.yaml" |
  jq '.checks.include = ["use-namespace", "read-secret-from-env-var", "privileged-container", "latest-tag", "no-read-only-root-fs", "non-isolated-pod", "default-service-account", "no-liveness-probe", "no-readiness-probe", "unset-cpu-requirements", "unset-memory-requirements"]' > "$scratch/.kube-linter.yaml"
for root in manifests/kustomize/overlays/db manifests/kustomize/options/catalog/base manifests/kustomize/options/controller/overlays/base manifests/kustomize/options/controller/default manifests/kustomize/options/ui/overlays/istio; do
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
        image: example.invalid/catalog:latest
        env:
        - name: CREDENTIAL
          valueFrom:
            secretKeyRef:
              name: credentials
              key: password
YAML
done
cd "$scratch"
check_profile() {
  local profile="$1" expected_status="$2" expected_checks="$3" status=0 actual_checks
  KUBE_LINTER_FAIL_ON_FINDINGS=true KUBE_LINTER_PROFILE_EXCLUDES=use-namespace \
    make "lint-manifests/$profile" > "$scratch/$profile.log" 2>&1 || status=$?
  actual_checks=$(grep -o 'check: [^,]*' "$scratch/$profile.log" | sed 's/^check: //' | LC_ALL=C sort | paste -sd, - || true)
  if [ "$status" = "$expected_status" ] && [ "$actual_checks" = "$expected_checks" ]; then
    printf 'PASS profile-exceptions/%s: exit=%s checks=%s\n' "$profile" "$status" "$actual_checks"
  else
    printf 'FAIL profile-exceptions/%s: exit=%s checks=%s (expected exit=%s checks=%s)\n' \
      "$profile" "$status" "$actual_checks" "$expected_status" "$expected_checks" >&2
    cat "$scratch/$profile.log" >&2
    exit 1
  fi
}
check_profile registry-db 2 'no-readiness-probe,read-secret-from-env-var'
check_profile catalog-base 0 ''
check_profile controller-base 2 'default-service-account,no-liveness-probe,no-readiness-probe,read-secret-from-env-var,unset-cpu-requirements,unset-memory-requirements,use-namespace,use-namespace'
check_profile controller-default 2 'default-service-account,no-liveness-probe,no-readiness-probe,read-secret-from-env-var,unset-cpu-requirements,unset-memory-requirements,use-namespace,use-namespace'
check_profile ui-istio 2 'default-service-account,no-liveness-probe,no-readiness-probe,read-secret-from-env-var,unset-cpu-requirements,unset-memory-requirements,use-namespace,use-namespace'

# Profile exclusions must not override pre-existing global exclusions.
printf '        securityContext:\n          privileged: true\n' >> "$scratch/manifests/kustomize/overlays/db/deployment.yaml"
check_profile registry-db 2 'no-readiness-probe,privileged-container,read-secret-from-env-var'
jq '.checks.exclude = ["privileged-container"]' "$scratch/.kube-linter.yaml" > "$scratch/config.json"
mv "$scratch/config.json" "$scratch/.kube-linter.yaml"
check_profile registry-db 2 'no-readiness-probe,read-secret-from-env-var'

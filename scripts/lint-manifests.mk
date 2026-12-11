# Explicit, independent Kustomize deployment profiles.
LINT_PROFILES := registry-db controller-base controller-default catalog-base ui-istio registry-istio csi

# Default to no profile exclusions, overriding inherited environment values.
KUBE_LINTER_PROFILE_EXCLUDES :=
export KUBE_LINTER_PROFILE_EXCLUDES

# Profile-specific exceptions are documented next to the checks in
# .kube-linter.yaml and in docs/kube-linter-assessment.md.
lint-manifests/registry-db: KUBE_LINTER_PROFILE_EXCLUDES := use-namespace,default-service-account,no-liveness-probe,no-read-only-root-fs,non-isolated-pod,unset-cpu-requirements,unset-memory-requirements,latest-tag
lint-manifests/controller-base: KUBE_LINTER_PROFILE_EXCLUDES := latest-tag,no-read-only-root-fs,non-isolated-pod
lint-manifests/controller-default: KUBE_LINTER_PROFILE_EXCLUDES := latest-tag,no-read-only-root-fs,non-isolated-pod
lint-manifests/catalog-base: KUBE_LINTER_PROFILE_EXCLUDES := use-namespace,read-secret-from-env-var,default-service-account,no-liveness-probe,no-readiness-probe,no-read-only-root-fs,non-isolated-pod,unset-cpu-requirements,unset-memory-requirements,latest-tag
lint-manifests/ui-istio: KUBE_LINTER_PROFILE_EXCLUDES := latest-tag,no-read-only-root-fs,non-isolated-pod

.PHONY: lint-manifests print-lint-profiles $(addprefix lint-manifests/,$(LINT_PROFILES))

lint-manifests/registry-db:
	bash ./scripts/lint-manifests.sh registry-db manifests/kustomize/overlays/db/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/overlays/db

lint-manifests/controller-base:
	bash ./scripts/lint-manifests.sh controller-base manifests/kustomize/options/controller/overlays/base/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/controller/overlays/base

lint-manifests/controller-default:
	bash ./scripts/lint-manifests.sh controller-default manifests/kustomize/options/controller/default/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/controller/default

lint-manifests/catalog-base:
	bash ./scripts/lint-manifests.sh catalog-base manifests/kustomize/options/catalog/base/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/catalog/base

lint-manifests/ui-istio:
	bash ./scripts/lint-manifests.sh ui-istio manifests/kustomize/options/ui/overlays/istio/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/ui/overlays/istio

lint-manifests/registry-istio:
	bash ./scripts/lint-manifests.sh registry-istio manifests/kustomize/options/istio/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/istio

lint-manifests/csi:
	bash ./scripts/lint-manifests.sh csi manifests/kustomize/options/csi/kustomization.yaml \
	  sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm manifests/kustomize/options/csi

lint-manifests: ## Validate custom controls and all manifest profiles
	@test -n "$(strip $(LINT_PROFILES))" || { echo "No manifest profiles configured" >&2; exit 1; }; \
	  failed=0; bash ./tests/kube-linter/custom-checks.sh || failed=1; \
	  bash ./tests/kube-linter/profile-exceptions.sh || failed=1; \
	  for profile in $(LINT_PROFILES); do \
	    $(MAKE) --no-print-directory lint-manifests/$$profile || failed=1; \
	  done; exit $$failed

print-lint-profiles:
	@printf '%s\n' $(LINT_PROFILES)

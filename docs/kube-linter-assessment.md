# kube-linter manifest assessment

Consumer checkout: 8b10491aa16f10b2b392e79998b347445ab7cb93. Skill: b48118329104bc2d2f4707dd0dd8dbc884e402d6. Operator reference: opendatahub-io/model-registry-operator 094a58c0cac80558645a1621f1771db7074d562f, internal/controller/config/defaults.go:43 (embedded catalog templates). This does not establish release-specific operator deployment scope.

## Reproduction

Each candidate profile was rendered independently with `GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm <root>`, filtered with `github.com/mikefarah/yq/v4@v4.54.3 eval --header-preprocess=false 'select(. != null)' -`, and linted with `golang.stackrox.io/kube-linter/cmd/kube-linter@v0.8.3 lint --config <skill-baseline> --fail-if-no-objects-found --fail-on-invalid-resource --format json`. Raw renders contain generated Secrets and remain in private scratch, not this report.

## Check selection

The registry, catalog, and UI profiles render Deployments and StatefulSets with image, probe, resource, identity, security-context, and secret-reference fields. The corresponding container-security, image, reliability, service-account, and secret checks remain enabled. The controller profiles render a manager Deployment and RBAC bindings. The baseline RBAC checks and all three CEL checks therefore remain enabled, with their positive and negative controls included. Service and NetworkPolicy checks remain enabled because the rendered profiles contain workloads and Services; an absent policy currently produces `non-isolated-pod` findings. `use-namespace` remains enabled except in the registry-db and catalog-base profiles, whose install commands supply namespaces externally. The matrix below records observed diagnostics; an absence of findings does not establish check behavior without a fixture.

## Check matrix

The attributed baseline is enabled with two profile-specific check exceptions described below. Counts show diagnostics from the approved profiles, with the controller probe-port fix verified separately. A zero count is not proof that a check covers every kind.

| Check | Findings across renders |
|---|---:|
| `privileged-container` | 0 |
| `privilege-escalation-container` | 0 |
| `run-as-non-root` | 0 |
| `host-network` | 0 |
| `host-pid` | 0 |
| `host-ipc` | 0 |
| `docker-sock` | 0 |
| `sensitive-host-mounts` | 0 |
| `writable-host-mount` | 0 |
| `no-read-only-root-fs` | 7 |
| `drop-net-raw-capability` | 0 |
| `unsafe-proc-mount` | 0 |
| `unsafe-sysctls` | 0 |
| `cluster-admin-role-binding` | 0 |
| `access-to-secrets` | 0 |
| `wildcard-in-rules` | 0 |
| `access-to-create-pods` | 0 |
| `no-system-group-binding` | 0 |
| `sa-subject-namespace` | 0 |
| `sa-subject-exists` | 0 |
| `env-var-secret` | 0 |
| `read-secret-from-env-var` | 0 |
| `default-service-account` | 3 |
| `non-existent-service-account` | 0 |
| `privileged-ports` | 0 |
| `ssh-port` | 0 |
| `exposed-services` | 0 |
| `non-isolated-pod` | 7 |
| `no-liveness-probe` | 2 |
| `no-readiness-probe` | 1 |
| `liveness-port` | 0 |
| `readiness-port` | 0 |
| `dangling-servicemonitor` | 0 |
| `unset-cpu-requirements` | 4 |
| `unset-memory-requirements` | 4 |
| `use-namespace` | 0 |
| `duplicate-env-var` | 0 |
| `latest-tag` | 5 |

## Findings by profile

All selected roots rendered and filtered successfully. The underlying kube-linter and the default wrapper fail on findings. Profiles overlap, so findings are not all unique.

### overlays/db — lint 1; 11 findings

- `default-service-account` — Deployment/model-registry-db
- `no-liveness-probe` — Deployment/model-registry-db
- `no-read-only-root-fs` — Deployment/model-registry-db
- `non-isolated-pod` — Deployment/model-registry-db
- `unset-cpu-requirements` — Deployment/model-registry-db
- `unset-memory-requirements` — Deployment/model-registry-db
- `latest-tag` — Deployment/model-registry-deployment
- `no-read-only-root-fs` — Deployment/model-registry-deployment
- `non-isolated-pod` — Deployment/model-registry-deployment
- `unset-cpu-requirements` — Deployment/model-registry-deployment
- `unset-memory-requirements` — Deployment/model-registry-deployment

### options/controller/overlays/base — lint 1; 3 findings

- `latest-tag` — Deployment/controller-controller-manager
- `no-read-only-root-fs` — Deployment/controller-controller-manager
- `non-isolated-pod` — Deployment/controller-controller-manager

### options/controller/default — lint 1; 3 findings

- `latest-tag` — Deployment/controller-controller-manager
- `no-read-only-root-fs` — Deployment/controller-controller-manager
- `non-isolated-pod` — Deployment/controller-controller-manager

### options/catalog/base — lint 1; 13 findings

- `default-service-account` — Deployment/model-catalog-server
- `latest-tag` — Deployment/model-catalog-server
- `no-read-only-root-fs` — Deployment/model-catalog-server
- `non-isolated-pod` — Deployment/model-catalog-server
- `unset-cpu-requirements` — Deployment/model-catalog-server
- `unset-memory-requirements` — Deployment/model-catalog-server
- `default-service-account` — StatefulSet/model-catalog-postgres
- `no-liveness-probe` — StatefulSet/model-catalog-postgres
- `no-read-only-root-fs` — StatefulSet/model-catalog-postgres
- `no-readiness-probe` — StatefulSet/model-catalog-postgres
- `non-isolated-pod` — StatefulSet/model-catalog-postgres
- `unset-cpu-requirements` — StatefulSet/model-catalog-postgres
- `unset-memory-requirements` — StatefulSet/model-catalog-postgres

### options/ui/overlays/istio — lint 1; 3 findings

- `latest-tag` — Deployment/model-registry-ui
- `no-read-only-root-fs` — Deployment/model-registry-ui
- `non-isolated-pod` — Deployment/model-registry-ui

### options/istio — lint 0; 0 findings

No baseline diagnostics.

### options/csi — lint 0; 0 findings

No baseline diagnostics.

The controller manager declares its existing health-probe port 8081. Both controller profiles were re-linted: `liveness-port` and `readiness-port` fell from one finding per profile to zero, with three unrelated findings remaining per profile.

## Interpretation and prospective exceptions

Classification for the profile list above: missing probes, resource requirements, explicit service accounts, writable root filesystems are observed manifest gaps. Missing namespace fields in roots installed using `kubectl -n` are a render-context limitation. SecretKeyRef environment variables, mutable image tags, and the lack of NetworkPolicies require deployment-specific decisions; the static render alone cannot establish their operational necessity or effective isolation. Controller probe-port findings were resolved and verified separately, as noted above.

- `use-namespace` is excluded in registry-db and catalog-base because their documented install commands supply `-n` externally. Scope: every object in those profiles. This loses detection of explicitly default or missing namespaces in those profiles; there is no equivalent guard within them. Other profiles retain the check. Re-arm by removing `use-namespace` from both profile assignments in `scripts/lint-manifests.mk` when installation namespaces are represented in the render.
- `read-secret-from-env-var` is excluded in catalog-base because its catalog Deployment intentionally uses SecretKeyRef for PGUSER, PGPASSWORD, and HF_API_KEY. Scope: every object in that profile. This loses detection of secrets exposed via environment variables throughout that profile, including future objects; there is no equivalent guard there. Other profiles retain the check. Re-arm by removing `read-secret-from-env-var` from the catalog-base assignment when that exposure should be enforced.
- `latest-tag` identifies placeholder or mutable tags; no exception is justified merely because a deployment may override one.
- The excluded development-only standalone UI renders a cluster-admin binding for `user@example.com`; the owner chose to retain it. The selected profiles do not cover that binding.
- NetworkPolicy, resource, security-context, probe, and identity findings remain unresolved; remediation and narrow exceptions need individual evidence and approval. The two profile-specific exceptions above are the only check exclusions.

## Custom check controls

The positive and negative custom-check controls run against the consumer config through `make lint-manifests`. Each positive control emitted exactly one finding for its check and exited nonzero; each negative control stayed clean. Profile-exception fixture controls verify the two exclusions remain scoped and preserve pre-existing global exclusions.

## Coverage limits

The covered inputs are listed below. Runtime-generated objects and externally owned operator templates are outside this checkout; effective runtime RBAC, admission, install-time namespace and image overrides are not established by this static pass. Custom resources such as the CSI ClusterStorageContainer may be parsed without their behavior being validated. Catalog odh/rhoai/rh-mcp deployment provenance remains unresolved.

## Onboarding

Onboarding paths: `.kube-linter.yaml`, `scripts/lint-manifests.sh`, `scripts/lint-manifests.mk`, `.github/workflows/kube-linter.yml`, `docs/kube-linter-assessment.md`, `tests/kube-linter/custom-checks.sh`, and six `tests/kube-linter/fixtures/{no-system-group-binding,sa-subject-namespace,sa-subject-exists}-{positive,negative}.yaml` fixtures. Modified paths: `Makefile`, `Dockerfile.odh`, `cmd/csi/Dockerfile.csi`. The Dockerfiles need the included registry before invoking Make. Manifest fixes require a separate review and approval.

The canonical local and CI command is `make lint-manifests`. Findings, render failures, and operational errors fail by default. The currently selected checks report 33 findings, so the workflow remains red until they are resolved or individually dispositioned. The `kube-linter` job is not yet a required branch-protection check; enabling it requires repository administrator access. Existing protection requires `ci/prow/images` and the active ODH-Require-PRs ruleset requires a review.

## Approved exclusions and scope decisions

- `overlays/postgres`: used by Kind and test scripts; no separate production deployment entry point established.
- `overlays/db-odh`: used by Python and async-upload test setup; the ODH operator owns separate runtime templates.
- `options/catalog/overlays/odh`: its README explicitly describes a development example.
- `options/catalog/overlays/rhoai`: extends that development overlay; no production consumer established.
- `options/catalog/overlays/rh-mcp`: no production consumer established; revisit when deployment evidence appears.
- `options/ui/overlays/standalone`: used by Tilt development; the owner chose to keep its example cluster-admin binding. This binding is outside the selected scope.
- `options/catalog/options/istio`: owner-confirmed obsolete and missing an authorization policy. Its routing and authorization resources are not linted; the catalog README still references it.
- Demo/e2e fixtures, development infrastructure, samples, externally owned operator templates, and generated release copies are not independent production sources. The optional skill-catalog-settings component is not composed into any selected root.

Unverified exclusions are coverage limits, not proof that a profile is never deployed. Add a profile after establishing a production consumer.

## Covered input inventory

### Kustomize render inputs

Inputs are recursively referenced existing files; generator env files are names only, with no values. These roots were approved for coverage.
57 distinct referenced files across 7 approved profiles.

### overlays/db

- manifests/kustomize/base/kustomization.yaml
- manifests/kustomize/base/model-registry-configmap.yaml
- manifests/kustomize/base/model-registry-deployment.yaml
- manifests/kustomize/base/model-registry-sa.yaml
- manifests/kustomize/base/model-registry-service.yaml
- manifests/kustomize/overlays/db/kustomization.yaml
- manifests/kustomize/overlays/db/model-registry-db-deployment.yaml
- manifests/kustomize/overlays/db/model-registry-db-pvc.yaml
- manifests/kustomize/overlays/db/model-registry-db-service.yaml
- manifests/kustomize/overlays/db/params.env
- manifests/kustomize/overlays/db/patches/model-registry-deployment.yaml
- manifests/kustomize/overlays/db/secrets.env

### options/controller/overlays/base

- manifests/kustomize/options/controller/default/kustomization.yaml
- manifests/kustomize/options/controller/default/manager_metrics_patch.yaml
- manifests/kustomize/options/controller/default/metrics_service.yaml
- manifests/kustomize/options/controller/manager/kustomization.yaml
- manifests/kustomize/options/controller/manager/manager.yaml
- manifests/kustomize/options/controller/overlays/base/kustomization.yaml
- manifests/kustomize/options/controller/overlays/base/params.env
- manifests/kustomize/options/controller/overlays/base/replacements.yaml
- manifests/kustomize/options/controller/rbac/kustomization.yaml
- manifests/kustomize/options/controller/rbac/leader_election_role.yaml
- manifests/kustomize/options/controller/rbac/leader_election_role_binding.yaml
- manifests/kustomize/options/controller/rbac/metrics_auth_role.yaml
- manifests/kustomize/options/controller/rbac/metrics_auth_role_binding.yaml
- manifests/kustomize/options/controller/rbac/metrics_reader_role.yaml
- manifests/kustomize/options/controller/rbac/role.yaml
- manifests/kustomize/options/controller/rbac/role_binding.yaml
- manifests/kustomize/options/controller/rbac/service_account.yaml

### options/controller/default

- manifests/kustomize/options/controller/default/kustomization.yaml
- manifests/kustomize/options/controller/default/manager_metrics_patch.yaml
- manifests/kustomize/options/controller/default/metrics_service.yaml
- manifests/kustomize/options/controller/manager/kustomization.yaml
- manifests/kustomize/options/controller/manager/manager.yaml
- manifests/kustomize/options/controller/rbac/kustomization.yaml
- manifests/kustomize/options/controller/rbac/leader_election_role.yaml
- manifests/kustomize/options/controller/rbac/leader_election_role_binding.yaml
- manifests/kustomize/options/controller/rbac/metrics_auth_role.yaml
- manifests/kustomize/options/controller/rbac/metrics_auth_role_binding.yaml
- manifests/kustomize/options/controller/rbac/metrics_reader_role.yaml
- manifests/kustomize/options/controller/rbac/role.yaml
- manifests/kustomize/options/controller/rbac/role_binding.yaml
- manifests/kustomize/options/controller/rbac/service_account.yaml

### options/catalog/base

- manifests/kustomize/options/catalog/base/deployment.yaml
- manifests/kustomize/options/catalog/base/hf-api-key.env
- manifests/kustomize/options/catalog/base/kustomization.yaml
- manifests/kustomize/options/catalog/base/mcp-sources.yaml
- manifests/kustomize/options/catalog/base/postgres-service.yaml
- manifests/kustomize/options/catalog/base/postgres-statefulset.yaml
- manifests/kustomize/options/catalog/base/postgres.env
- manifests/kustomize/options/catalog/base/service.yaml
- manifests/kustomize/options/catalog/base/skill-sources.yaml
- manifests/kustomize/options/catalog/base/sources.yaml

### options/ui/overlays/istio

- manifests/kustomize/options/ui/base/kustomization.yaml
- manifests/kustomize/options/ui/base/model-registry-ui-deployment.yaml
- manifests/kustomize/options/ui/base/model-registry-ui-role.yaml
- manifests/kustomize/options/ui/base/model-registry-ui-service-account.yaml
- manifests/kustomize/options/ui/base/model-registry-ui-service.yaml
- manifests/kustomize/options/ui/overlays/istio/authorization-policy-ui.yaml
- manifests/kustomize/options/ui/overlays/istio/destination-rule-ui.yaml
- manifests/kustomize/options/ui/overlays/istio/kustomization.yaml
- manifests/kustomize/options/ui/overlays/istio/model-registry-ui-service.yaml
- manifests/kustomize/options/ui/overlays/istio/virtual-service.yaml
- manifests/kustomize/options/ui/overlays/kubeflow/kustomization.yaml
- manifests/kustomize/options/ui/overlays/kubeflow/model-registry-ui-deployment.yaml

### options/istio

- manifests/kustomize/options/istio/destination-rule.yaml
- manifests/kustomize/options/istio/istio-authorization-policy.yaml
- manifests/kustomize/options/istio/kustomization.yaml
- manifests/kustomize/options/istio/virtual-service.yaml

### options/csi

- manifests/kustomize/options/csi/clusterstoragecontainer.yaml
- manifests/kustomize/options/csi/kustomization.yaml

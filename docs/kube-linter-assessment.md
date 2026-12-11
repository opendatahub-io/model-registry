# kube-linter manifest assessment

Consumer checkout: 8b10491aa16f10b2b392e79998b347445ab7cb93. Skill: b48118329104bc2d2f4707dd0dd8dbc884e402d6. Operator reference: opendatahub-io/model-registry-operator 094a58c0cac80558645a1621f1771db7074d562f, internal/controller/config/defaults.go:43 (embedded catalog templates). This does not establish release-specific operator deployment scope.

## Reproduction

Each candidate profile was rendered independently with `GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm <root>`, filtered with `github.com/mikefarah/yq/v4@v4.54.3 eval --header-preprocess=false 'select(. != null)' -`, and linted with `golang.stackrox.io/kube-linter/cmd/kube-linter@v0.8.3 lint --config <skill-baseline> --fail-if-no-objects-found --fail-on-invalid-resource --format json`. Raw renders contain generated Secrets and remain in private scratch, not this report.

## Check selection

The registry, catalog, UI and controller profiles render application workloads and RBAC. The attributed baseline and three custom CEL checks remain included, with profile-specific exceptions recorded inline in `.kube-linter.yaml` and below. These exceptions accept gaps in enforcement to avoid changing workload behavior. A clean result does not establish safety or runtime correctness.

## Check matrix

The attributed baseline is enabled with profile-specific check exceptions described below. An excluded check is not evaluated for any object in the affected profile, including future objects. A zero count is not proof that a check covers every kind or that excluded findings were false positives.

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
| `no-read-only-root-fs` | 0 |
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
| `default-service-account` | 0 |
| `non-existent-service-account` | 0 |
| `privileged-ports` | 0 |
| `ssh-port` | 0 |
| `exposed-services` | 0 |
| `non-isolated-pod` | 0 |
| `no-liveness-probe` | 0 |
| `no-readiness-probe` | 0 |
| `liveness-port` | 0 |
| `readiness-port` | 0 |
| `dangling-servicemonitor` | 0 |
| `unset-cpu-requirements` | 0 |
| `unset-memory-requirements` | 0 |
| `use-namespace` | 0 |
| `duplicate-env-var` | 0 |
| `latest-tag` | 0 |

## Findings and approved profile exceptions

The original strict run reported 33 findings after the two earlier exceptions. The following requested profile-wide exceptions suppress those findings and the same checks for future objects in those profiles. They are risk-acceptance decisions; the evidence does not prove the original findings were false positives. The checks remain enabled in profiles not listed. For each exception, remove its check name from the listed assignments in `scripts/lint-manifests.mk` to re-arm it.

| Check | Excluded profiles | Evidence and signal lost |
|---|---|---|
| `use-namespace` | registry-db, catalog-base | Installation uses `kubectl -n`; explicit or missing default-namespace mistakes in those profiles are no longer reported. |
| `read-secret-from-env-var` | catalog-base | Catalog uses SecretKeyRef environment variables; environment-secret exposure in that profile is no longer reported. |
| `no-read-only-root-fs` | registry-db, controller-base, controller-default, catalog-base, ui-istio | Existing containers omit the setting; writable-root warnings in these profiles are no longer reported. |
| `non-isolated-pod` | registry-db, controller-base, controller-default, catalog-base, ui-istio | No matching policy was found in these renders; missing isolation in these profiles is no longer reported. External policies are unverified. |
| `latest-tag` | registry-db, controller-base, controller-default, catalog-base, ui-istio | These renders contain latest tags; future mutable image tags in these profiles are no longer reported. Release overrides are not established for every image. |
| `unset-cpu-requirements` | registry-db, catalog-base | Server and database workloads omit CPU requests; missing CPU requirements in those profiles are no longer reported. External defaults are unverified. |
| `unset-memory-requirements` | registry-db, catalog-base | Server and database workloads omit memory limits; missing memory requirements in those profiles are no longer reported. External defaults are unverified. |
| `default-service-account` | registry-db, catalog-base | MySQL, catalog, and PostgreSQL omit explicit accounts; default account use in those profiles is no longer reported. Effective permissions are unknown. |
| `no-liveness-probe` | registry-db, catalog-base | MySQL and PostgreSQL omit liveness probes; missing liveness probes in those profiles are no longer reported. |
| `no-readiness-probe` | catalog-base | Catalog PostgreSQL omits a readiness probe; missing readiness probes in that profile are no longer reported. |

No equivalent guard for the excluded checks has been established within their excluded profiles. The baseline's remaining checks, including RBAC and custom CEL checks, stay active. The controller manager's existing health port is declared and its probe-port checks remain active.

## Custom check controls

The positive and negative custom-check controls run against the consumer config through `make lint-manifests`. Each positive control emitted exactly one finding for its check and exited nonzero; each negative control stayed clean. Profile-exception fixture controls verify the two exclusions remain scoped and preserve pre-existing global exclusions.

## Coverage limits

The covered inputs are listed below. Runtime-generated objects and externally owned operator templates are outside this checkout; effective runtime RBAC, admission, install-time namespace and image overrides are not established by this static pass. Custom resources such as the CSI ClusterStorageContainer may be parsed without their behavior being validated. Catalog odh/rhoai/rh-mcp deployment provenance remains unresolved.

## Onboarding

Onboarding paths: `.kube-linter.yaml`, `scripts/lint-manifests.sh`, `scripts/lint-manifests.mk`, `.github/workflows/kube-linter.yml`, `docs/kube-linter-assessment.md`, `tests/kube-linter/custom-checks.sh`, and six `tests/kube-linter/fixtures/{no-system-group-binding,sa-subject-namespace,sa-subject-exists}-{positive,negative}.yaml` fixtures. Modified paths: `Makefile`, `Dockerfile.odh`, `cmd/csi/Dockerfile.csi`. The Dockerfiles need the included registry before invoking Make. Manifest fixes require a separate review and approval.

The canonical local and CI command is `make lint-manifests`. Findings, render failures, and operational errors fail by default. After the requested profile exceptions, the currently selected checks report no findings in the assessed profiles. The `kube-linter` job is not yet a required branch-protection check; enabling it requires repository administrator access. Existing protection requires `ci/prow/images` and the active ODH-Require-PRs ruleset requires a review.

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

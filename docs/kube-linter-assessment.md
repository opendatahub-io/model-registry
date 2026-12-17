# kube-linter manifest assessment

Deployment baseline on ODH `main`: [`5f277f395`](https://github.com/opendatahub-io/model-registry/commit/5f277f39587831c13af59f8d3e2d85fa74d0b3d4). Skill: b48118329104bc2d2f4707dd0dd8dbc884e402d6. Operator reference: opendatahub-io/model-registry-operator 094a58c0cac80558645a1621f1771db7074d562f, internal/controller/config/defaults.go:43 (embedded catalog templates). This does not establish release-specific operator deployment scope.

## Reproduction

Each candidate profile was rendered independently with `GOFLAGS= GOWORK=off GOTOOLCHAIN=auto go run sigs.k8s.io/kustomize/kustomize/v5@v5.5.0 build --enable-helm <root>`, filtered with `github.com/mikefarah/yq/v4@v4.54.3 eval --header-preprocess=false 'select(. != null)' -`, and linted with `golang.stackrox.io/kube-linter/cmd/kube-linter@v0.8.3 lint --config <skill-baseline> --fail-if-no-objects-found --fail-on-invalid-resource --format json`. Raw renders contain generated Secrets and remain in private scratch, not this report.

## Check selection

The registry, catalog, UI and controller profiles render application workloads and RBAC. All selected checks run on each profile. The lint-only Kustomizations in `tests/kube-linter/profiles/` add exceptions to individual resources after composing the deployment roots.

## Check matrix

The first column of counts records findings from the pinned linter before exceptions. The second records findings after adding the resource annotations below.

| Check | Before exceptions | After exceptions |
|---|---:|---:|
| `privileged-container` | 0 | 0 |
| `privilege-escalation-container` | 0 | 0 |
| `run-as-non-root` | 0 | 0 |
| `host-network` | 0 | 0 |
| `host-pid` | 0 | 0 |
| `host-ipc` | 0 | 0 |
| `docker-sock` | 0 | 0 |
| `sensitive-host-mounts` | 0 | 0 |
| `writable-host-mount` | 0 | 0 |
| `no-read-only-root-fs` | 7 | 0 |
| `drop-net-raw-capability` | 0 | 0 |
| `unsafe-proc-mount` | 0 | 0 |
| `unsafe-sysctls` | 0 | 0 |
| `cluster-admin-role-binding` | 0 | 0 |
| `access-to-secrets` | 0 | 0 |
| `wildcard-in-rules` | 0 | 0 |
| `access-to-create-pods` | 0 | 0 |
| `no-system-group-binding` | 0 | 0 |
| `sa-subject-namespace` | 0 | 0 |
| `sa-subject-exists` | 0 | 0 |
| `env-var-secret` | 0 | 0 |
| `read-secret-from-env-var` | 3 | 0 |
| `default-service-account` | 3 | 0 |
| `non-existent-service-account` | 0 | 0 |
| `privileged-ports` | 0 | 0 |
| `ssh-port` | 0 | 0 |
| `exposed-services` | 0 | 0 |
| `non-isolated-pod` | 7 | 0 |
| `no-liveness-probe` | 2 | 0 |
| `no-readiness-probe` | 1 | 0 |
| `liveness-port` | 2 | 0 |
| `readiness-port` | 2 | 0 |
| `dangling-servicemonitor` | 0 | 0 |
| `unset-cpu-requirements` | 4 | 0 |
| `unset-memory-requirements` | 4 | 0 |
| `use-namespace` | 8 | 0 |
| `duplicate-env-var` | 0 | 0 |
| `latest-tag` | 5 | 0 |

## Findings and resource exceptions

Rendering the deployment roots at the ODH `main` baseline with kube-linter v0.8.3 reports 48 findings across seven profiles. `registry-istio` and `csi` report zero. Each controller profile contributes two probe-port findings because its HTTP probes use port 8081 and the manager does not declare that container port.

Each row identifies the affected rendered resource, the check results and their classification. The two controller profiles produce separate findings for the same resource. Registry and catalog resources have no namespace in the render. Controller and UI resources render in `kubeflow`.

| Profile | Rendered resource | Check and evidence | Classification | Count |
|---|---|---|---|---:|
| `registry-db` | `Service/model-registry-db` | `use-namespace`. The render omits the namespace and the [install command](../manifests/kustomize/README.md#kubeflow-central-dashboard-installation) supplies it with `-n`. | Render limitation | 1 |
| `registry-db` | `Service/model-registry-service` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `registry-db` | `Deployment/model-registry-db` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `registry-db` | `Deployment/model-registry-db` | `default-service-account`, `no-liveness-probe`, `no-read-only-root-fs`, `non-isolated-pod`, `unset-cpu-requirements`, `unset-memory-requirements`. The [MySQL pod template](../manifests/kustomize/overlays/db/model-registry-db-deployment.yaml) omits an explicit service account, liveness probe, read-only root, CPU request and memory limit. The profile renders no matching NetworkPolicy. | Observed manifest gaps | 6 |
| `registry-db` | `Deployment/model-registry-deployment` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `registry-db` | `Deployment/model-registry-deployment` | `latest-tag`, `no-read-only-root-fs`, `non-isolated-pod`, `unset-cpu-requirements`, `unset-memory-requirements`. The [registry container](../manifests/kustomize/base/model-registry-deployment.yaml) uses `quay.io/opendatahub/model-registry:latest` and omits a read-only root, CPU request and memory limit. The profile renders no matching NetworkPolicy. | Observed manifest gaps | 5 |
| `controller-base` | `Deployment/controller-controller-manager` | `latest-tag`, `no-read-only-root-fs`, `non-isolated-pod`. The [manager container](../manifests/kustomize/options/controller/manager/manager.yaml) uses `ghcr.io/kubeflow/hub/controller:latest` and omits a read-only root. The [default Kustomization](../manifests/kustomize/options/controller/default/kustomization.yaml) leaves the metrics policy opt-in. | Observed manifest gaps | 3 |
| `controller-default` | `Deployment/controller-controller-manager` | `latest-tag`, `no-read-only-root-fs`, `non-isolated-pod`. The installer root renders the same image and security context with no matching NetworkPolicy. | Observed manifest gaps | 3 |
| `controller-base`, `controller-default` | `Deployment/controller-controller-manager` | `liveness-port` and `readiness-port`. The [manager](../manifests/kustomize/options/controller/manager/manager.yaml) binds `:8081`, and both probes target 8081. The shipped container omits the matching `containerPort` declaration. Each check fires in both profiles. | Observed manifest gaps | 4 |
| `catalog-base` | `Service/model-catalog` | `use-namespace`. The [install command](../manifests/kustomize/options/catalog/README.md#deployment) supplies it with `-n`. | Render limitation | 1 |
| `catalog-base` | `Service/model-catalog-postgres` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `catalog-base` | `Deployment/model-catalog-server` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `catalog-base` | `Deployment/model-catalog-server` | `read-secret-from-env-var`. The [catalog container](../manifests/kustomize/options/catalog/base/deployment.yaml) uses `secretKeyRef` for `PGUSER`, `PGPASSWORD`, and the optional `HF_API_KEY`, one finding per variable. | Expected configuration | 3 |
| `catalog-base` | `Deployment/model-catalog-server` | `default-service-account`, `latest-tag`, `no-read-only-root-fs`, `non-isolated-pod`, `unset-cpu-requirements`, `unset-memory-requirements`. The catalog container uses `ghcr.io/kubeflow/hub/server:latest`. The pod template omits an explicit service account, read-only root, CPU request and memory limit. The profile renders no matching NetworkPolicy. | Observed manifest gaps | 6 |
| `catalog-base` | `StatefulSet/model-catalog-postgres` | `use-namespace`. The install command supplies the namespace. | Render limitation | 1 |
| `catalog-base` | `StatefulSet/model-catalog-postgres` | `default-service-account`, `no-liveness-probe`, `no-readiness-probe`, `no-read-only-root-fs`, `non-isolated-pod`, `unset-cpu-requirements`, `unset-memory-requirements`. The [PostgreSQL pod template](../manifests/kustomize/options/catalog/base/postgres-statefulset.yaml) omits an explicit service account, both probes, read-only root, CPU request and memory limit. The profile renders no matching NetworkPolicy. | Observed manifest gaps | 7 |
| `ui-istio` | `Deployment/model-registry-ui` | `latest-tag`, `no-read-only-root-fs`, `non-isolated-pod`. The [UI base](../manifests/kustomize/options/ui/base/kustomization.yaml) sets `ghcr.io/kubeflow/hub/ui:latest`. The [container](../manifests/kustomize/options/ui/base/model-registry-ui-deployment.yaml) omits a read-only root and the profile renders no matching NetworkPolicy. | Observed manifest gaps | 3 |
| | | **Total** | | **48** |

Each annotated object skips only the check named in its `ignore-check.kube-linter.io/<check>` annotation. This also skips future findings from that check on the same object. Both controller lint profiles use the same exception component. The deployment roots render independently of these lint patches. The probe-port annotations skip port declaration checks on this controller Deployment. Remove them when the shipped manager declares the probe port. External defaults, image overrides, and network policies remain unverified.

Remove the corresponding annotation from the lint-only patch to restore a check. The findings table records the evidence for each exception and the check whose coverage it removes. Track the onboarding and exception review in [RHAI-138188](https://redhat.atlassian.net/browse/RHAI-138188).

## Custom check controls

The controls run against the consumer config through `make lint-manifests`. The three CEL checks each have a passing and a failing fixture. The ServiceAccount name mismatch is tested separately from a namespace mismatch. The object exception fixture verifies that an annotated Service is exempt while a second Service in the same file still fails `use-namespace`.

## Coverage limits

The covered inputs are listed below. Runtime-generated objects and externally owned operator templates are outside this checkout; effective runtime RBAC, admission, install-time namespace and image overrides are not established by this static pass. Custom resources such as the CSI ClusterStorageContainer may be parsed without their behavior being validated. Catalog odh/rhoai/rh-mcp deployment provenance remains unresolved.

## Onboarding

Onboarding paths: `.kube-linter.yaml`, `scripts/lint-manifests.sh`, `scripts/lint-manifests.mk`, `.github/workflows/kube-linter.yml`, `docs/kube-linter-assessment.md`, `tests/kube-linter/custom-checks.sh`, the fixtures in `tests/kube-linter/fixtures/`, and the lint Kustomizations in `tests/kube-linter/profiles/`. Modified paths: `Makefile`, `Dockerfile.odh`, `cmd/csi/Dockerfile.csi`. The Dockerfiles need the included registry before invoking Make. Manifest fixes require a separate review and approval.

The canonical local and CI command is `make lint-manifests`. Findings, render failures, and operational errors fail by default. After the resource exceptions, all seven assessed profiles pass.

The required status check is still pending. After the workflow reaches `opendatahub-io/model-registry:main` and registers a successful run there, a repository administrator must add `kube-linter` from GitHub Actions to the required status checks for `main`. Keep the existing `ci/prow/images` requirement and the review ruleset. Verify that both check names appear in branch protection and that a new PR targeting `main` shows `kube-linter` as required. See the [GitHub branch protection instructions](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule).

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

The seven deployment roots below reference 57 distinct files. The inventory lists generator env files by name. `registry-istio` and `csi` render their deployment roots directly. The other profiles use these lint entry points and the same deployment inputs listed below.

- `tests/kube-linter/profiles/registry-db/kustomization.yaml`
- `tests/kube-linter/profiles/controller-base/kustomization.yaml`
- `tests/kube-linter/profiles/controller-default/kustomization.yaml`
- `tests/kube-linter/profiles/catalog-base/kustomization.yaml`
- `tests/kube-linter/profiles/ui-istio/kustomization.yaml`

Both controller entry points include `tests/kube-linter/profiles/controller-exceptions/kustomization.yaml`.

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

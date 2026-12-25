# AGENTS.md

Instructions for AI coding tools. Read [CONTRIBUTING.md](CONTRIBUTING.md) first: it covers setup, commands, pull
requests and the rules for using AI.

## Layout

- `api/v1alpha1`: API types, the source for the CRDs
- `controllers`: reconcilers for the management cluster
- `controllers/soot`: reconcilers that work inside the tenant clusters
- `internal/resources`: the objects Kamaji creates for a tenant
- `internal/builders/controlplane`: the tenant control plane Deployment
- `internal/datastore`: datastore drivers
- `internal/webhook`: defaulting and validation

## Never edit by hand

| Generated files | Edit instead | Then run |
| --- | --- | --- |
| `zz_generated.deepcopy.go` | types in `api/v1alpha1` | `make generate` |
| `charts/kamaji/crds`, `charts/kamaji-crds/hack` | types in `api/v1alpha1` | `make manifests` |
| `charts/kamaji/controller-gen` | `+kubebuilder` markers in the Go code | `make manifests` |
| `docs/content/reference/api.md` | types in `api/v1alpha1` | `make manifests apidoc` |
| `README.md` in both charts | `values.yaml` or `README.md.gotmpl` | `make -C charts/<chart> docs` |

- `charts/kamaji/controller-gen/crd-conversion.yaml` is the exception: it's written by hand, and `make manifests` copies
  it to `charts/kamaji-crds/hack`.
- CI doesn't check `make generate`, so an outdated `zz_generated.deepcopy.go` can go unnoticed.
- The `crds` target in the `Makefile` picks each CRD by its position in the output. Update it when you add a new kind.

## Tenant isolation

Tenants can share a datastore, and write access to a `TenantControlPlane` is untrusted. See the scope in
[SECURITY.md](SECURITY.md).

- Keep datastore users, schemas and key prefixes unique per tenant.
- Treat every value from a `TenantControlPlane` as untrusted input, for example in SQL statements, file paths and
  container arguments.

## Tests

- Every logic change needs a unit test next to the code.
- Add a test in `e2e/` only when it needs a real cluster: tenant startup, datastores, migration, upgrades, worker join.

## Before you finish

- Run `make test` (it needs Docker) and `make golint`.
- Start new Go files with the license header from `hack/boilerplate.go.txt`.

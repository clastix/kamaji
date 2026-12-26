<!-- Title: Conventional Commits, for example "fix(helm): honour serviceAccount.create". See CONTRIBUTING.md. -->

Closes #

## What and why

<!-- The problem, and how this PR solves it. -->

## Impact on users

<!-- What changes for someone who runs Kamaji, or "none". Breaking change: add "!" to the title and the upgrade steps here. -->

## Testing

<!-- Tests you added or ran, and any manual check. -->

- Tenant Kubernetes version:
- Datastore driver (etcd, MySQL, PostgreSQL, NATS):

## Notes for the reviewer

<!-- Where to look first, open questions, and AI tools if you used any. -->

## Checklist

- [ ] Existing `TenantControlPlane` objects keep working after the upgrade, or the steps are above
- [ ] Tenants that share a `DataStore` stay isolated from each other
- [ ] Docs are updated, or don't need a change
- [ ] Generated files are committed (`make generate manifests apidoc`, chart docs), or don't need a change

# Datastore

A critical part of any Kubernetes control plane is its datastore, the system that persists the cluster’s state, configuration, and operational data. In Kamaji, this requirement is addressed with flexibility and scalability in mind, allowing you to choose the best storage backend for your needs and to manage many clusters efficiently.

Kamaji’s architecture decouples the control plane from its underlying datastore. Instead of each Tenant Cluster running its own dedicated datastore instance, Kamaji enables you to share datastores across multiple Tenant Clusters, or assign a dedicated datastore to each Tenant Cluster where needed. This approach optimizes resource usage, simplifies operations, and supports a variety of backend technologies.

## Supported Datastore Backends

Kamaji supports several options for persisting Tenant Cluster state:

- **etcd:**  
  The default and most widely used Kubernetes datastore. You can deploy one or more etcd clusters in the Management Cluster and assign them to Tenant Control Planes as needed.

- **SQL Databases:**  
  For environments where etcd is not ideal, Kamaji integrates with [kine](https://github.com/k3s-io/kine), allowing you to use MySQL or PostgreSQL-compatible databases as the backend for Tenant Clusters.

!!! info "NATS"
    The support of [NATS](https://nats.io/) is still experimental, mostly because multi-tenancy is not (yet) supported in NATS.

## Declarative Management

Datastores are managed declaratively using the `DataStore` Custom Resource Definition (CRD). This makes it easy to define, configure, and assign datastores to Tenant Control Planes, and fits naturally into GitOps and Infrastructure as Code workflows.

## Pooling and Scalability

By default, Kamaji can persist all Tenant Clusters’ data in a single datastore, but you can also create pools of datastores and assign clusters based on resource requirements, performance needs, or organizational policies. This pooling capability is especially useful for large-scale environments, where distributing the load across multiple datastores ensures resilience and scalability.

Kamaji’s roadmap includes a datastore scheduler, which will automatically assign new Tenant Clusters to the most appropriate datastore in the pool, further reducing operational overhead.

## Exclusive etcd Datastores

On a shared etcd datastore, compaction applies to every Tenant Cluster at once, so Kamaji runs the Tenant Control Plane API servers with `--etcd-compaction-interval=0` and leaves compaction to etcd itself.
Since Kubernetes v1.34, the API server serves paginated lists from its cache (the `ListFromCacheSnapshot` feature gate), and it only learns about compaction when it compacts etcd itself: with compaction disabled, continue tokens never expire.

An etcd `DataStore` can be dedicated to a single Tenant Control Plane by setting `exclusive: true`:

```yaml
apiVersion: kamaji.clastix.io/v1alpha1
kind: DataStore
metadata:
  name: etcd-dedicated
spec:
  driver: etcd
  exclusive: true
  # endpoints and tlsConfig as for any etcd DataStore
```

For an exclusive `DataStore`, Kamaji grants the Tenant Control Plane's etcd user the `root` role, required by etcd to compact, and doesn't force the compaction interval anymore:
the API server compacts every 5 minutes, unless `--etcd-compaction-interval` is set in the API server extra arguments.

The first `TenantControlPlane` using an exclusive `DataStore`, also as an override, claims it: its reference is stored in `status.claimedBy`.
When another `TenantControlPlane` refers to the same `DataStore`, it is rejected by the admission webhook, or its reconciliation fails and is blocked, while the claiming one keeps working.
The same applies to `DataStore` objects using the NATS driver.
This check protects against configuration mistakes, and isn't a security boundary between administrators: see the [Threat Model](threat-model.md).

The claim is released only when the claiming `TenantControlPlane` is deleted: removing an override, or migrating to another `DataStore`, doesn't release it, since its etcd user still exists there.

If the claim is missing, as after an upgrade or a [restore](../guides/backup-and-restore.md), the only `TenantControlPlane` with its data on the `DataStore` (`status.storage.dataStoreName`) takes it, or the only one referring to it if none has.
In any other case all of them are blocked until the additional references are removed, or the claim is set by hand:

```bash
kubectl patch datastore etcd-dedicated --subresource=status --type=merge \
  -p '{"status":{"claimedBy":{"namespace":"default","name":"tenant-00"}}}'
```

The `exclusive` field is immutable: to move a Tenant Control Plane to an exclusive datastore, use the live migration.

!!! info "etcd auto-compaction"
    etcd's own auto-compaction (`--auto-compaction-retention`) can stay enabled, but the API server doesn't learn about the revisions it compacts.

## Live Migration

Operational needs change over time, and Kamaji makes it easy to adapt. You can live-migrate a Tenant Cluster’s data from one datastore to another, as long as they use the same backend driver, without manual backup and restore steps. This feature simplifies Day 2 operations and helps you optimize your infrastructure as your requirements evolve.

!!! info "Datastore Migration"
    Currently, live data migration is only available between datastores having the same driver.


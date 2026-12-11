# Datastore Defragmentation

A `DataStore` with the `etcd` driver keeps the state of several Tenant Control Planes in the same `etcd` cluster. `etcd` never shrinks its database file on its own: without defragmentation, the file keeps the size of its largest past usage, and it can reach the `etcd` storage quota, when `etcd` stops accepting writes for **every** Tenant Control Plane using the `DataStore`.

Kamaji can periodically defragment the `etcd` members backing a `DataStore`. This guide explains why it's needed, how Kamaji does it, and how to enable, monitor, and troubleshoot it.

!!! info "etcd driver only"
    The defragmentation is supported only by `DataStore` objects with the `etcd` driver, such as the ones created by [kamaji-etcd](https://github.com/clastix/kamaji-etcd): the API rejects the `spec.defragmentation` field with any other driver.

## Why etcd needs defragmentation

`etcd` keeps the history of its keys: every write creates a new *revision*, rather than overwriting the previous value, so that clients can read past values, and resume a watch from a past revision, as the Kubernetes API server does. Three mechanisms govern how this history takes up the disk.

| Mechanism                               | What it does                                                  | Scope                                    | Effect on the database file                                                                  |
|-----------------------------------------|---------------------------------------------------------------|------------------------------------------|----------------------------------------------------------------------------------------------|
| Compaction                              | Discards the revisions older than a given one                 | The whole cluster, replicated by Raft    | None: the space freed stays in the file as free pages, reused by the next writes             |
| Defragmentation                         | Rewrites the database file without its free pages             | A single member, never replicated        | The file shrinks to the size in use                                                          |
| Storage quota (`--quota-backend-bytes`) | Limits the size of the database file                          | Each member                              | When exceeded, `etcd` raises a `NOSPACE` alarm, and the whole cluster accepts only reads and deletions |

Two consequences follow:

- Compaction alone doesn't keep the database under its quota, since the quota applies to the size of the file, free pages included. A database grown with a burst of writes, e.g. by a Tenant Control Plane since deleted, along with its keys, keeps its size until it's defragmented.
- Defragmentation is expensive: a member being defragmented doesn't serve reads and writes until it's done. Since it's not replicated, every member must be defragmented on its own, one at a time to keep the quorum.

!!! warning "The NOSPACE alarm must be disarmed"
    Once the `NOSPACE` alarm is raised, `etcd` keeps rejecting writes even after the defragmentation reclaims the space, until the alarm is disarmed with `etcdctl alarm disarm`: Kamaji doesn't disarm it. The scheduled defragmentation is meant to keep the database far from its quota, before the alarm is raised. See the [etcd maintenance guide](https://etcd.io/docs/v3.5/op-guide/maintenance/#space-quota).

## How Kamaji defragments a DataStore

Kamaji is only one of the three components taking part in the defragmentation.

| Component                   | Responsibility                                                                                                                                                                       |
|-----------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Kamaji                      | Translates the `spec.defragmentation` of the `DataStore` into a `CronJob`, and a `Secret` with the `etcd` credentials, keeps them in sync, deletes the old `Jobs`, and reports the outcome in the `DataStore` status |
| kube-controller-manager     | Its CronJob controller creates a `Job` at every schedule, and its Job controller creates the `Pod` of the `Job`                                                                    |
| [etcd-defrag](https://github.com/ahrtr/etcd-defrag) | Running in the `Pod`, it discovers every member from the `etcd` cluster member list, checks they're all healthy, and defragments the ones matching the [rule](#defragmentation-rule) one at a time, the leader last. It's a tool maintained by an `etcd` maintainer |

```text
             Kamaji                         kube-controller-manager
DataStore ───────────► CronJob + Secret ──────────────────────────► Job ──► Pod (etcd-defrag) ──► etcd members
    ▲                                       at every schedule        │
    │                                                                │
    └──────────── Kamaji watches the CronJob and its Jobs ◄──────────┘
                  and reports their outcome in the DataStore status
```

### Kamaji doesn't run its own scheduler

Kamaji doesn't evaluate the schedule, nor wakes up periodically to check whether it's time to defragment: it hands the schedule over to a native Kubernetes `CronJob`, and kube-controller-manager starts the `Jobs`. This has some consequences:

- The defragmentation runs even when Kamaji isn't running, e.g. while it's upgraded: its outcome is reported in the `DataStore` status once Kamaji is back.
- The defragmentation runs even when the `DataStore` reconciliation is [paused](pausing.md): the `kamaji.clastix.io/paused` annotation stops Kamaji from updating the `CronJob` and the status, not the `CronJob` from starting `Jobs`. To stop the defragmentation, [disable it](#disable-the-defragmentation).
- The schedule and its time zone are validated by the Kubernetes API server when Kamaji writes the `CronJob`, rather than when the `DataStore` is created or updated: see [Schedule and time zone](#schedule-and-time-zone).
- The standard Kubernetes tooling works with it: `kubectl get cronjobs`, the events of the `CronJob` and its `Jobs`, and `kubectl create job --from=cronjob/...` to [run a defragmentation now](#run-a-defragmentation-now).

### How the status stays up to date

Kamaji doesn't requeue the `DataStore` periodically either: it reacts to the events of the objects involved, and every defragmentation generates some of them.

| Event                                                                                                     | What Kamaji does                                                                               |
|-----------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------|
| The `DataStore` is created or updated                                                                     | Creates, updates, or deletes the `CronJob` and the `Secret`                                    |
| The `CronJob` changes, e.g. when kube-controller-manager updates its `status.lastScheduleTime` at every schedule, or it's deleted | Reports the schedule times, and restores the `CronJob` fields it manages, or the `CronJob` itself |
| A defragmentation `Job` is created, changes, e.g. when it completes or fails, or it's deleted             | Reports the outcome of the most recent `Job`, and deletes the older ones                       |
| The credentials `Secret`, or a `Secret` referenced by the `DataStore` TLS configuration, changes         | Copies the rotated certificates to the credentials `Secret`                                    |
| Kamaji starts                                                                                             | Reconciles every `DataStore`, catching up with what happened while Kamaji wasn't running       |

As a safety net, every `DataStore` is reconciled again at every cache resync period, set by the `--cache-resync-period` flag, `10h` by default.

While Kamaji isn't running, nothing above happens, and two things are worth knowing:

- The `DataStore` certificates rotated in the meantime aren't copied to the credentials `Secret`: a defragmentation starting in that window connects with the previous ones, and fails if they're expired, or no more trusted.
- When several `Jobs` run in that window, `lastExecution` reports only the most recent one, while `lastScheduleTime` and `lastSuccessfulTime`, copied from the `CronJob` status, keep reporting the most recent schedule and success.

## Requirements

**The `DataStore` client certificate is issued for the `root` user.** `etcd` grants the defragmentation only to users with the `root` role, and the `CronJob` connects with the client certificate of the `DataStore`, `spec.tlsConfig.clientCertificate`, which is mandatory: without it, Kamaji reports an error in the `DataStore` status. The client certificate generated by `kamaji-etcd` has the `root` common name, as shown by the following command, where the `Secret` is the one referenced by `spec.tlsConfig.clientCertificate.certificate.secretReference`:

```shell
kubectl -n kamaji-system get secret kamaji-etcd-client-certs -o jsonpath='{.data.tls\.crt}' | base64 -d | openssl x509 -noout -subject
subject=O = system:masters, CN = root
```

**The `etcd` cluster compacts itself.** etcd-defrag runs with `--compaction=false`: by default, it would compact the history up to the latest revision, dropping all of it. The watchers resuming from a past revision, such as the API servers of the Tenant Control Planes, would get an error, and have to list all their resources again. `kamaji-etcd` already compacts the history with its periodic auto-compaction, set by `--auto-compaction-mode=periodic` and `--auto-compaction-retention=5m`. Without any compaction, the history keeps growing, and the defragmentation has little to reclaim.

**The storage quota is known.** etcd-defrag doesn't retrieve the storage quota from `etcd`: the `quotaBackendBytes` field must match the `--quota-backend-bytes` flag of the `etcd` members. It defaults to `8Gi`, the quota set by `kamaji-etcd`. See [Storage quota](#storage-quota).

**Kamaji knows its own namespace.** The `CronJob`, its `Jobs`, and the credentials `Secret` live in the namespace where Kamaji runs, set by the `--pod-namespace` flag, or the `POD_NAMESPACE` environment variable. The Helm chart sets the latter: when Kamaji runs outside of a `Pod`, e.g. in local development, the flag must be set. Kamaji watches the `CronJobs` of that namespace only, and the Helm chart grants the permissions on them, and on the `Pods` of the defragmentation `Jobs`, with the `kamaji-manager-role` `Role` in its release namespace, rather than cluster-wide.

## Enable the defragmentation

The `spec.defragmentation.schedule` field enables the defragmentation:

```yaml
apiVersion: kamaji.clastix.io/v1alpha1
kind: DataStore
metadata:
  name: default
spec:
  driver: etcd
  # endpoints and tlsConfig as generated by kamaji-etcd
  defragmentation:
    # every Sunday at 03:00
    schedule: "0 3 * * 0"
    timeZone: Europe/Rome
    # defragment a member only when it exceeds 80% of the quota, or when at least 200MiB can be reclaimed
    rule: "dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024"
    # the --quota-backend-bytes value of the etcd members: 8Gi by default, as set by kamaji-etcd
    quotaBackendBytes: 8Gi
```

The same on an existing `DataStore`:

```shell
kubectl patch datastore default --type=merge -p '{"spec":{"defragmentation":{"schedule":"0 3 * * 0","timeZone":"Europe/Rome"}}}'
```

!!! warning "DataStores managed by Helm or GitOps"
    When the `DataStore` is managed by a tool, such as the `kamaji-etcd` Helm chart, or a GitOps controller, the defragmentation must be set in its source: otherwise, the next upgrade or synchronization of the tool removes it, and Kamaji disables the defragmentation.

### What Kamaji creates

Since a `DataStore` is cluster-scoped, while a `CronJob` isn't, the defragmentation objects live in the Kamaji namespace, rather than in a namespace of the `DataStore`. They're named after the `DataStore` UID, rather than its name, keeping them unique and short enough.

| Object    | Name                                         | Created by               | Owned by    | Content                                                                                   |
|-----------|----------------------------------------------|--------------------------|-------------|-------------------------------------------------------------------------------------------|
| `Secret`  | `defrag-<DataStore UID>`                     | Kamaji                   | `DataStore` | The `DataStore` CA certificate `ca.crt`, client certificate `tls.crt`, and private key `tls.key` |
| `CronJob` | `defrag-<DataStore UID>`                     | Kamaji                   | `DataStore` | The schedule, and the template of the `Jobs` running etcd-defrag                          |
| `Job`     | `defrag-<DataStore UID>-<schedule time>`     | kube-controller-manager  | `CronJob`   | A single attempt of defragmentation: the suffix is the schedule time, in minutes since the Unix epoch |
| `Pod`     | `defrag-<DataStore UID>-<schedule time>-<random>` | kube-controller-manager | `Job`  | The etcd-defrag container, with the credentials `Secret` mounted read-only                |

All of them have the `kamaji.clastix.io/component=defrag` label, and all of them but the `Pod` have the `kamaji.clastix.io/datastore` annotation, with the `DataStore` name. The `CronJob` is also reported in the `DataStore` status:

```shell
kubectl get datastore default -o jsonpath='{.status.defragmentation.cronJob}'
kamaji-system/defrag-1974fd62-203e-4042-8cd6-1a7ec9c564a4

kubectl -n kamaji-system get cronjobs,jobs,pods,secrets -l kamaji.clastix.io/component=defrag
```

Kamaji keeps the `CronJob` and the `Secret` in sync with the `DataStore`, the rotation of its certificates included: a manual change to the fields it manages is reverted, and a deleted `CronJob` or `Secret` is created again. Since the `DataStore` owns them, they're garbage collected along with it.

!!! warning "The Secret holds the etcd root credentials"
    The credentials `Secret` holds the private key of the `root` client certificate: whoever can read `Secrets` in the Kamaji namespace gets full access to the `etcd` cluster. Restrict the access to the Kamaji namespace accordingly.

### Schedule and time zone

The `schedule` field follows the [Cron format](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#schedule-syntax) of the Kubernetes `CronJob`, macros such as `@weekly` included. The `timeZone` field is a name of the [tz database](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones), such as `Etc/UTC`: when unset, the schedule follows the time zone of kube-controller-manager.

Since a member being defragmented doesn't serve requests, for a time growing with the size of its database, the schedule should fall in a period of low traffic for the Tenant Control Planes.

!!! warning "The schedule is validated when Kamaji writes the CronJob"
    The `DataStore` API checks only that the `schedule` and `timeZone` fields aren't empty: an invalid value, such as `0 3 * *`, or the `Mars/Olympus_Mons` time zone, is accepted in the `DataStore`, and rejected by the Kubernetes API server when Kamaji writes the `CronJob`. Kamaji reports the error in the `DataStore` status, with the `ReconciliationFailed` reason, and doesn't retry until the `DataStore` changes, since retrying can't fix it.
    
    If the `CronJob` already exists, it keeps its previous settings: **the previous schedule keeps running** until the error is fixed.

Two defragmentations never overlap: the `CronJob` doesn't start a new `Job` while the previous one is still running. Since a stuck `Job` would block the next ones, a `Job` still active after `activeDeadlineSeconds`, `3600` by default, the time spent pending included, is terminated, and reported as failed.

A `Job` runs a single attempt: a failed defragmentation isn't retried until the next schedule. This way, the outcome of a `Job` is the one of its only `Pod`, whose output is reported in the `DataStore` status.

### Defragmentation rule

The `rule` field skips the defragmentation of the members that don't need it, since it's an expensive operation: a member being defragmented doesn't serve requests until it's done. It's a boolean expression evaluated for each member, supporting the arithmetic (`+ - * / %`), comparison (`== != < > <= >=`), and logical (`&& || !`) operators, parentheses, decimal numbers, and the following variables.

| Variable       | Description                                                         |
|----------------|---------------------------------------------------------------------|
| `dbSize`       | Physically allocated size of the member database, in bytes          |
| `dbSizeInUse`  | Logically used size of the member database, in bytes                |
| `dbSizeFree`   | Size of the member database not in use, in bytes, defined as `dbSize - dbSizeInUse` |
| `dbQuota`      | Storage quota, in bytes, as set by `quotaBackendBytes`              |
| `dbQuotaUsage` | Ratio of the storage quota in use, defined as `dbSize/dbQuota`      |

For example, `dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024` defragments a member when its database exceeds 80% of the quota, or when at least 200MiB can be reclaimed. The API rejects a rule with other characters, or other variables.

When the rule is unset, every member is defragmented, at every schedule.

### Storage quota

The `quotaBackendBytes` field is the storage quota of the `etcd` members, and it must match their `--quota-backend-bytes` flag: etcd-defrag doesn't retrieve it from `etcd`, and requires it to evaluate the `dbQuota` and `dbQuotaUsage` variables of the rule. It defaults to `8Gi`, the quota set by `kamaji-etcd`.

It's a [quantity](https://kubernetes.io/docs/reference/kubernetes-api/common-definitions/quantity/), such as `16Gi`, or a number of bytes, such as `17179869184`, and it must be a positive whole number of bytes.

### Image, resources, scheduling, and further arguments

| Field                                 | Description                                                                                                          |
|---------------------------------------|----------------------------------------------------------------------------------------------------------------------|
| `image`                               | etcd-defrag image, `ghcr.io/ahrtr/etcd-defrag:v0.48.0` by default                                                     |
| `imagePullSecrets`                    | Secrets pulling the image, which must exist in the Kamaji namespace                                                  |
| `activeDeadlineSeconds`               | Duration a defragmentation `Job` can be active, pending included, `3600` by default                                  |
| `jobsHistoryLimit`                    | Number of the most recent defragmentation `Jobs` retained, regardless of their outcome, `10` by default, up to `100` |
| `resources`                           | Requests and limits of the etcd-defrag container, none by default; resource claims aren't supported                  |
| `nodeSelector`, `tolerations`, `affinity` | Scheduling constraints of the defragmentation `Pod`                                                              |
| `podSecurityContext`, `securityContext`   | Security contexts of the defragmentation `Pod`, and of its container: by default, compliant with the `restricted` Pod Security Standard |
| `extraArgs`                           | Further [etcd-defrag arguments](https://github.com/ahrtr/etcd-defrag#usage), such as `--command-timeout` for large databases |

The `Pod` doesn't talk to the Kubernetes API server: its service account token isn't mounted. It needs to reach the `etcd` endpoints of the `DataStore` from the Kamaji namespace, network policies included.

etcd-defrag only drives the defragmentation, which every `etcd` member carries out on its own, so its container needs few resources. Without `resources`, it declares no requests or limits: a `ResourceQuota` on CPU or memory in the Kamaji namespace then rejects its `Pod`, unless a `LimitRange` provides default ones.

Kamaji manages the following etcd-defrag arguments:

| Argument                                  | Value                                                                                                  |
|-------------------------------------------|--------------------------------------------------------------------------------------------------------|
| `--endpoints`                             | The `DataStore` endpoints, `spec.endpoints`, with the `https://` scheme                                |
| `--cluster`                               | Defragments every member of the cluster member list, rather than only the endpoints                    |
| `--cacert`, `--cert`, `--key`             | The files of the credentials `Secret`                                                                  |
| `--compaction=false`                      | The `etcd` cluster is expected to compact itself: see [Requirements](#requirements)                    |
| `--continue-on-error=false`               | Stops at the first member failing: see below                                                           |
| `--etcd-storage-quota-bytes`              | The `quotaBackendBytes` field                                                                          |
| `--defrag-rule`                           | The `rule` field, when set                                                                             |

Kamaji runs etcd-defrag with `--continue-on-error=false`: since a member keeps being defragmented even when etcd-defrag gives up on it, moving to the next one could leave the cluster without quorum. As the last occurrence of a flag wins, `extraArgs` can override it, as the other arguments managed by Kamaji, except `--endpoints`, whose values are appended to the `DataStore` endpoints.

#### Clusters with control plane nodes only

The defragmentation `Pod` has no tolerations by default: on a cluster whose nodes all have the `node-role.kubernetes.io/control-plane:NoSchedule` taint, such as a kubeadm cluster without worker nodes, it stays `Pending`. Since `activeDeadlineSeconds` counts the time spent pending, the `DataStore` reports the `Job` as `Running` until it fails with `DeadlineExceeded`, and the `Job` blocks the following schedules meanwhile. Tolerating the taint lets the `Pod` run on the control plane nodes:

```yaml
spec:
  defragmentation:
    schedule: "0 3 * * 0"
    tolerations:
    - key: node-role.kubernetes.io/control-plane
      operator: Exists
      effect: NoSchedule
```

The tolerations apply from the next `Job`, since the `Pod` of a `Job` already pending keeps its own: delete that `Job`, and [run a defragmentation now](#run-a-defragmentation-now) to avoid waiting for the next schedule.

## Verify the defragmentation

Right after enabling it, the `DataStore` reports the defragmentation as scheduled, with the `CronJob` created:

```shell
kubectl get datastore default -o jsonpath='{.status.conditions[?(@.type=="kamaji.clastix.io/DataStoreDefragmentation")].message}'
The defragmentation is scheduled with "0 3 * * 0".

kubectl -n kamaji-system get cronjob defrag-1974fd62-203e-4042-8cd6-1a7ec9c564a4
NAME                                          SCHEDULE    TIMEZONE      SUSPEND   ACTIVE   LAST SCHEDULE   AGE
defrag-1974fd62-203e-4042-8cd6-1a7ec9c564a4   0 3 * * 0   Europe/Rome   False     0        <none>          5s
```

After the first schedule, the `DataStore` reports its outcome:

```shell
kubectl get datastores -o wide
NAME      DRIVER   READY   DEFRAGMENTATION   AGE
default   etcd     true    Succeeded         8d
```

The output of etcd-defrag is available as long as its `Job` is retained:

```shell
kubectl -n kamaji-system logs job/defrag-1974fd62-203e-4042-8cd6-1a7ec9c564a4-29939680
Performing health check.
...
3 endpoint(s) need to be defragmented: [...]
Defragmenting endpoint "https://kamaji-etcd-1.kamaji-etcd.kamaji-system.svc.cluster.local:2379"
Finished defragmenting etcd endpoint "https://kamaji-etcd-1.kamaji-etcd.kamaji-system.svc.cluster.local:2379". took 34.281032ms
...
The defragmentation is successful.
```

## Run a defragmentation now

A defragmentation can be started outside of its schedule by creating a `Job` from the `CronJob`:

```shell
kubectl -n kamaji-system create job defrag-manual --from=cronjob/defrag-1974fd62-203e-4042-8cd6-1a7ec9c564a4
```

The `Job` inherits the label and the annotation of the `CronJob` template, and it's owned by the `CronJob`: Kamaji reports its outcome in the `DataStore` status, and counts it in the [retained Jobs](#jobs-retention), as a scheduled one.

!!! warning "A manual Job can overlap with a scheduled one"
    kube-controller-manager prevents the overlap only between the `Jobs` it creates. Before creating one by hand, check that no defragmentation `Job` is running, and avoid doing it close to the schedule.

## Defragmentation status

The `DataStore` status reports the outcome of the defragmentation:

```yaml
status:
  conditions:
  - type: kamaji.clastix.io/DataStoreDefragmentation
    status: "False"
    reason: DefragmentationFailed
    message: 'The defragmentation Job defrag-3f6c8d2e-...-29412180 failed: BackoffLimitExceeded: ...'
  defragmentation:
    cronJob: kamaji-system/defrag-3f6c8d2e-...
    lastScheduleTime: "2026-12-06T02:00:00Z"
    lastSuccessfulTime: "2026-11-29T02:00:41Z"
    lastExecution:
      jobName: defrag-3f6c8d2e-...-29412180
      result: Failed
      startTime: "2026-12-06T02:00:00Z"
      completionTime: "2026-12-06T02:00:12Z"
      error: |-
        BackoffLimitExceeded: Job has reached the specified backoff limit
        Failed to defragment etcd member "https://kamaji-etcd-1.kamaji-etcd.kamaji-system.svc.cluster.local:2379". took 3.4ms. (rpc error: code = Unknown desc = auth: permission denied)
        1 (total 3) endpoint(s) failed to be defragmented.
```

| Field                    | Description                                                                                                     |
|--------------------------|-----------------------------------------------------------------------------------------------------------------|
| `cronJob`                | Namespaced name of the `CronJob` scheduling the defragmentation                                                |
| `lastScheduleTime`       | Last time a `Job` was scheduled, copied from the `CronJob` status                                              |
| `lastSuccessfulTime`     | Last time a `Job` succeeded, copied from the `CronJob` status                                                  |
| `lastExecution.jobName`  | Name of the most recent `Job`                                                                                   |
| `lastExecution.result`   | `Running`, `Succeeded`, or `Failed`, also shown by `kubectl get datastores -o wide`                             |
| `lastExecution.error`    | The `Job` failure reason, followed by the last lines of the etcd-defrag output, when its `Pod` still exists, or `JobDeleted` for a `Job` deleted while running |

The output of a `Pod` terminated upon exceeding `activeDeadlineSeconds` isn't available: the `error` reports only the `DeadlineExceeded` reason of the `Job`.

A `Job` deleted while running, e.g. by hand to stop a stuck defragmentation, is reported as `Failed`, with the `JobDeleted` reason, and without `completionTime`, since Kamaji can't know when etcd-defrag was stopped. The member being defragmented at that time completes its defragmentation anyway, since `etcd` carries it on, while the remaining members are skipped. The outcome of a deleted `Job` stays in `lastExecution` until the next `Job` runs, rather than the outcome of an older `Job` taking its place.

The `kamaji.clastix.io/DataStoreDefragmentation` condition summarizes it:

| Status    | Reason                      | When                                                                                                       |
|-----------|-----------------------------|------------------------------------------------------------------------------------------------------------|
| `True`    | `DefragmentationScheduled`  | The `CronJob` is ready, and no `Job` has run yet                                                           |
| `Unknown` | `DefragmentationRunning`    | The most recent `Job` is running                                                                           |
| `True`    | `DefragmentationSucceeded`  | The most recent `Job` succeeded                                                                            |
| `False`   | `DefragmentationFailed`     | The most recent `Job` failed: the message reports why                                                      |
| `False`   | `ReconciliationFailed`      | Kamaji cannot reconcile the `Secret`, the `CronJob`, or the status, e.g. due to an invalid schedule: the message reports the error |

The condition is absent when the defragmentation isn't scheduled.

## Jobs retention

Kamaji retains the most recent defragmentation `Jobs`, `10` by default as set by `jobsHistoryLimit`, regardless of their outcome: the older ones are deleted along with their `Pods`, while a `Job` still running is never deleted. The `CronJob` history limits are set to the same value, so that they never delete one of the `Jobs` retained.

## Disable the defragmentation

Unsetting the schedule disables the defragmentation, keeping the other settings to enable it again later:

```shell
kubectl patch datastore default --type=json -p '[{"op":"remove","path":"/spec/defragmentation/schedule"}]'
```

Removing the whole `spec.defragmentation` field does the same. Kamaji then:

- deletes the `CronJob`, along with its `Jobs` and their `Pods`, and the credentials `Secret`;
- removes `status.defragmentation`, and the `kamaji.clastix.io/DataStoreDefragmentation` condition, from the `DataStore` status.

A `Job` running at that time is deleted too: the member being defragmented completes its defragmentation anyway, since `etcd` carries it on even when etcd-defrag is gone, while the remaining members are skipped.

As explained in [Kamaji doesn't run its own scheduler](#kamaji-doesnt-run-its-own-scheduler), pausing the `DataStore` reconciliation doesn't disable the defragmentation.

## Troubleshooting

| Symptom                                                                       | Cause                                                                                                   | Solution                                                                                                     |
|-------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------|
| No `CronJob` named after the `DataStore`                                      | The `CronJob` is in the Kamaji namespace, named after the `DataStore` UID                               | Look for `status.defragmentation.cronJob`, or the `kamaji.clastix.io/component=defrag` label                |
| No `kamaji.clastix.io/DataStoreDefragmentation` condition                     | The schedule is unset, or the `DataStore` reconciliation was paused before the schedule was set        | Set `spec.defragmentation.schedule`, or remove the `kamaji.clastix.io/paused` annotation                   |
| `ReconciliationFailed`: the defragmentation requires the `DataStore` client certificate | The `DataStore` has no `spec.tlsConfig.clientCertificate`                                       | Set a client certificate issued for the `root` user                                                         |
| `ReconciliationFailed`: `CronJob.batch ... is invalid`                        | The schedule or the time zone is invalid, and the `CronJob` keeps its previous settings, if any         | Fix the `DataStore`: see [Schedule and time zone](#schedule-and-time-zone)                                  |
| `ReconciliationFailed`: Kamaji cannot create the `Secret` or the `CronJob`   | Kamaji doesn't know its namespace, or lacks the permissions on `CronJobs`                               | Set `--pod-namespace`, or `POD_NAMESPACE`, and check the `kamaji-manager-role` `Role` in the Kamaji namespace |
| `DefragmentationFailed`: `JobDeleted`                                         | The `Job` was deleted while running, by hand, or along with its `CronJob`                              | None: the next schedule runs a new `Job`, or [run a defragmentation now](#run-a-defragmentation-now)       |
| `DefragmentationFailed`: `auth: permission denied`                            | The client certificate isn't issued for a user with the `root` role                                     | Use a `root` client certificate: see [Requirements](#requirements)                                          |
| `DefragmentationRunning` for long, with the defragmentation `Pod` `Pending`  | No node fits the `Pod`, e.g. they all have the control plane taint: the `FailedScheduling` events of the `Pod` report why | Set `tolerations`, `nodeSelector`, or `affinity`: see [Clusters with control plane nodes only](#clusters-with-control-plane-nodes-only) |
| `DefragmentationFailed`: `DeadlineExceeded`                                   | The `Job` was active, pending included, longer than `activeDeadlineSeconds`                            | Check why the `Pod` was pending, e.g. its image or scheduling constraints, or raise `activeDeadlineSeconds` for large databases |
| `DefragmentationFailed`: TLS or connection errors                            | The `Pod` cannot reach the `etcd` endpoints, or the copied certificates are no more valid              | Check the network policies of the Kamaji namespace, and that Kamaji is running to copy rotated certificates |
| The `etcd` cluster still rejects writes with `mvcc: database space exceeded`  | The `NOSPACE` alarm is still raised                                                                     | Disarm it with `etcdctl alarm disarm`: see [Why etcd needs defragmentation](#why-etcd-needs-defragmentation) |

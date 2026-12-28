# Threat Model

This page describes who Kamaji trusts, what it protects, and which reports are handled as security vulnerabilities.
Read it before giving anyone access to the Kamaji APIs, and before [reporting a vulnerability](https://github.com/clastix/kamaji/blob/master/SECURITY.md).

## Kamaji APIs are administrator APIs

These APIs are meant only for administrators of the management cluster:

- `TenantControlPlane`
- `DataStore`, which is cluster-scoped
- `KubeconfigGenerator`, which is cluster-scoped
- with Cluster API, `KamajiControlPlane` and `KamajiControlPlaneTemplate`, which the Kamaji Control Plane Provider turns into `TenantControlPlane` objects

Anyone who can create or update these objects is a Kamaji administrator, and Kamaji trusts them.
A `TenantControlPlane` isn't a request from a tenant: it's the full definition of a control plane, written by someone who already controls the management cluster resources it uses.
For example, writing a `TenantControlPlane` lets you:

- run extra containers, mount any volume, and use any ServiceAccount of its namespace in the control plane Pods (`additionalContainers`, `additionalVolumes`, `serviceAccountName`). Only Pod Security Admission, or a policy engine, enforced in that namespace limits these.
- pass any flag, and any environment variable, including ones read from the Secrets of its namespace, to the control plane components (`extraArgs`, `extraEnvVars`).
- choose the `DataStore` holding the cluster data, and the `dataStoreOverrides` holding some of its resources.
- choose how the API server is exposed: Service type and annotations, Ingress and Gateway hostnames, certificate SANs.

A `DataStore` references Secrets in any namespace by name.
Kamaji reads them with its own permissions, and copies some of their content, such as certificate authorities and client certificates, into the namespaces of the Tenant Control Planes using that `DataStore`.

As a consequence, **Kamaji doesn't isolate administrators from each other**.
Anyone allowed to write a `TenantControlPlane` is trusted with every `DataStore` it can reference, including the data of the other Tenant Control Planes stored there.

The checks Kamaji runs on a `TenantControlPlane`, at admission or during reconciliation, protect against configuration mistakes, not against a hostile administrator.
For example, Kamaji refuses a second Tenant Control Plane on an [exclusive](datastore.md#exclusive-etcd-datastores) or NATS `DataStore`.
These checks aren't a security boundary.

## Actors and trust

| Actor | Trusted | Notes |
|-------|---------|-------|
| Management cluster administrators | Yes | Install Kamaji, write its APIs, and manage the data stores. |
| Kamaji controller | Yes | Runs with broad permissions in the management cluster: it reads the `DataStore` credentials, and writes the control plane Deployments and Secrets. |
| `DataStore` operators | Yes | Hold the data store root credentials and certificate authority keys. |
| Users who can read Secrets, or exec into Pods, in a Tenant Control Plane namespace | Yes, as administrators | They get the tenant cluster admin kubeconfig, and the `DataStore` credentials issued to that Tenant Control Plane. |
| Tenant cluster users, including cluster administrators of the tenant cluster | No | Use the tenant cluster through its API server. |
| Tenant worker nodes, and the workloads they run | No | Join the tenant cluster and talk to its API server. |
| Clients reaching the tenant API server endpoints | No | Authenticate against the tenant API server like against any Kubernetes API server. |

## What Kamaji protects

### The management cluster from tenant clusters

Tenant cluster users can have admin permissions on their cluster while staying isolated from the infrastructure.
Even as cluster administrator of a tenant cluster, a tenant cluster user must not be able to:

- access the management cluster API, or its nodes;
- read the credentials and keys that Kamaji keeps in the management cluster, such as the `DataStore` credentials, or the private keys of the tenant certificate authorities;
- read or change the data of another tenant cluster.

At the network level, this relies on the administrators restricting the egress of the control plane Pods: see [Outbound connections from the tenant API server](#outbound-connections-from-the-tenant-api-server).

Kamaji also manages objects inside the tenant cluster, such as the kubeadm configuration, CoreDNS, kube-proxy, and the Konnectivity agent.
Tenant cluster administrators can change or delete them and break their own cluster, but doing so must not give them access outside of it.

!!! note "Write Permissions"
    [Write Permissions](../guides/write-permissions.md) are enforced by a `ValidatingWebhookConfiguration` that Kamaji keeps reconciled in the tenant cluster.
    They're an operational control, for example to freeze a cluster during maintenance, and not a security boundary against tenant cluster administrators.

### Tenant clusters from each other

Tenant Control Planes sharing a `DataStore` get distinct credentials, scoped to their own data:
a role on a key prefix for etcd, and a database and user for the SQL drivers.
A tenant cluster user can only reach the data of their tenant cluster, through its API server.

NATS doesn't support multi-tenancy: a NATS `DataStore` serves a single Tenant Control Plane.

### Network exposure

The tenant API server endpoints are meant to be reachable by tenant cluster users and worker nodes, and are protected by the API server authentication and authorization.
Kamaji doesn't create `NetworkPolicy` objects: restricting network access to the control plane Pods, and to the data stores, is up to the administrators.

### Outbound connections from the tenant API server

The tenant API server runs as a Pod in the management cluster, and tenant cluster users can make it open connections:
for example, a tenant cluster administrator can create admission webhooks and aggregated `APIService` objects in the tenant cluster.

- Webhooks configured with a `url` are called from the control plane Pod, on the management cluster network, even when Konnectivity is enabled.
- Webhooks referencing a `Service`, and aggregated `APIService` objects, go through Konnectivity to the tenant cluster when it's enabled, and are called from the control plane Pod otherwise.

Unless egress is restricted, a tenant cluster user can use them to reach Services and endpoints of the management cluster, such as its API server, the control planes of other tenants, or a cloud metadata endpoint.
Kamaji doesn't block these connections.
Administrators must create `NetworkPolicy` objects in the Tenant Control Plane namespaces, limiting the egress of the control plane Pods to what they need: DNS, the data stores, and, if you allow it, the endpoints of the tenants' webhooks.

## Out of scope

The following aren't security vulnerabilities in Kamaji.
They may still be bugs: if so, open an issue on GitHub.

- Anything that requires creating, updating, or deleting a Kamaji API object, or a Cluster API object turned into one (`KamajiControlPlane`, `KamajiControlPlaneTemplate`). This includes:
    - referencing any `DataStore`, as the main data store or in `dataStoreOverrides`;
    - getting around the checks Kamaji runs during reconciliation, such as the exclusive and NATS `DataStore` single-tenant checks;
    - the capabilities of the control plane Pods: containers, volumes, ServiceAccounts, environment variables, and flags.
- Anything that requires reading Secrets, or exec'ing into Pods, in a Tenant Control Plane namespace or in the Kamaji namespace.
- Using credentials or network access obtained through any of the above, for example to reach a `DataStore` directly.
- A `ClusterClass`, or any other layer delegating Kamaji APIs to users, exposing fields that users shouldn't control.
  See [Delegating to users who aren't administrators](#delegating-to-users-who-arent-administrators).
- Connections the tenant API server opens for tenant cluster users, such as calls to their admission webhooks, reaching endpoints that the administrators haven't blocked with `NetworkPolicy` objects.
  See [Outbound connections from the tenant API server](#outbound-connections-from-the-tenant-api-server).
- Compromise of the management cluster, or of the Kamaji controller.
- Denial of service caused by administrators, for example by creating many Tenant Control Planes.
- Vulnerabilities in upstream components, such as Kubernetes, etcd, kine, or Konnectivity: report them to their projects.

## In scope

Examples of issues handled as security vulnerabilities:

- A tenant cluster user, a tenant worker node, or a tenant workload gaining access to the management cluster, to another tenant cluster, or to credentials kept in the management cluster.
- Kamaji exposing credentials or keys to the tenant cluster, or to unauthenticated clients, beyond what the documented configuration requires.
- Kamaji issuing credentials with broader permissions than documented for the configuration, for example an etcd user of a shared `DataStore` that can access keys outside of its own prefix.
- A principal without write access to the Kamaji APIs changing Kamaji API objects, or the resources Kamaji manages, through Kamaji.
- Insecure defaults, such as a component accepting unauthenticated or unencrypted connections when configured as documented.

## Delegating to users who aren't administrators

Kamaji has no built-in way to let users who aren't administrators create Tenant Control Planes.
If you need to, put a layer you control in front of the Kamaji APIs, and give users access to that layer only.

### With Cluster API: ClusterClass

With Cluster API, use [ClusterClass](../cluster-api/cluster-class.md):

- Administrators write the `ClusterClass` and its templates, including the `KamajiControlPlaneTemplate`.
- Users create `Cluster` objects that reference the `ClusterClass`, in their own namespace.
  They don't get write access to `ClusterClass`, `KamajiControlPlane`, `KamajiControlPlaneTemplate`, or `TenantControlPlane` objects.

Before delegating `Cluster` creation, enforce admission policies on creation and updates that require managed topology and restrict `spec.topology.class` and `spec.topology.classNamespace` to approved classes for each user or namespace, accounting for the namespace default when `classNamespace` is omitted. Constrain other built-in fields, such as Kubernetes version, replica counts, and network settings, according to the delegation policy; variable schemas don't constrain these fields.

Within an approved `ClusterClass`, each variable is input from an untrusted user that ends up in a Kamaji API.
When designing them:

- **Expose intents, not fields.** Prefer variables such as `region` or `size`, mapped by patches to values chosen by the administrators.
- **Constrain every variable**, for example with `enum`, `pattern`, `maximum`, or `maxLength`. A free-form string written to a Kamaji field gives users control over that field.
- **Don't let users choose arbitrary values** for:
    - `dataStoreName` and `dataStoreOverrides`;
    - the `extraArgs` of any component, `kine` included;
    - `deployment.extraContainers`, `deployment.extraInitContainers`, `deployment.extraVolumes`, `deployment.serviceAccountName`, `deployment.runtimeClassName`, `deployment.externalClusterReference`;
    - container images, and registry settings;
    - `network.serviceAnnotations`, `network.certSANs`, and the Ingress and Gateway hostnames;
    - `admissionControllers`.
- **Don't offer exclusive data stores through a shared variable.** An [exclusive](datastore.md#exclusive-etcd-datastores) `DataStore` is meant for a single Tenant Control Plane: assign it to a specific cluster, as an administrator.

For example, this variable lets users pick one of the data stores the administrators allow:

```yaml
variables:
- name: dataStoreName
  required: true
  schema:
    openAPIV3Schema:
      type: string
      enum: ["etcd-eu-1", "etcd-eu-2"]
      default: "etcd-eu-1"
patches:
- name: dataStore
  definitions:
  - selector:
      apiVersion: controlplane.cluster.x-k8s.io/v1alpha1
      kind: KamajiControlPlaneTemplate
      matchResources:
        controlPlane: true
    jsonPatches:
    - op: replace
      path: /spec/template/spec/dataStoreName
      valueFrom:
        variable: dataStoreName
```

Unless the control plane is deployed to an [external cluster](../cluster-api/external-cluster.md), the Tenant Control Plane and its Secrets are created in the namespace of the `Cluster`.
Those Secrets include the tenant cluster admin kubeconfig, and the `DataStore` credentials:
don't give users broad access to Secrets, or `pods/exec`, in those namespaces.

### Without Cluster API

Without Cluster API, keep the Kamaji APIs for administrators, and delegate through a layer that enforces your rules, for example:

- a GitOps workflow where administrators review every change before it's applied;
- admission policies, such as `ValidatingAdmissionPolicy`, Kyverno, or OPA Gatekeeper, that pin the allowed `DataStore` for each namespace and reject the fields users shouldn't set.

That layer becomes your security boundary: any field it doesn't restrict gives users administrator capabilities.

## Hardening the management cluster

- Install Kamaji in a dedicated namespace, and keep the `DataStore` credentials and certificate authority keys in a namespace only administrators and Kamaji can read.
- Run each Tenant Control Plane, or each team's Tenant Control Planes, in its own namespace, and limit who can read Secrets or exec into Pods there.
- Enforce Pod Security Admission in the Tenant Control Plane namespaces: see [Pod Security Standards](../guides/pod-security-restricted.md).
- Use `NetworkPolicy` objects, or firewall rules, so that only Kamaji and the control plane Pods can reach the data stores.
- Use `NetworkPolicy` objects to limit the egress of the control plane Pods, so that tenant webhooks can't reach the management cluster: see [Outbound connections from the tenant API server](#outbound-connections-from-the-tenant-api-server).

## Reporting a vulnerability

Follow the [security policy](https://github.com/clastix/kamaji/blob/master/SECURITY.md): report it privately, through a GitHub security advisory.

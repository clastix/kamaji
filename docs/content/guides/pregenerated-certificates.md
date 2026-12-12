# Provided certificates (`spec.security.pki`)

By default, Kamaji generates every certificate and key the Tenant Control Plane
needs: the Kubernetes CA, the API Server certificate, the kubelet client
certificate, the front proxy CA and client, and the service account key pair.

Some environments already manage these with their own PKI, for example
cert-manager issuers, Vault, or an existing cluster's CA. The
`spec.security.pki` block lets you point Kamaji at existing Secrets instead.
Kamaji then uses those certificates and keys rather than generating new ones.

Every entry is optional. Set only the certificates you want to supply and let
Kamaji generate the rest. An entry under `pki` always means "I provide this
one": `secretRef.name` is required.

## How it works

`spec.security.pki` references Secrets in the same namespace as the
TenantControlPlane. Each reference is validated by the admission webhook when
the TenantControlPlane is created or updated:

- The Secret must exist in the TenantControlPlane namespace.
- Certificate entries must contain `tls.crt` and `tls.key`, and they must form a
  valid pair. `ca` and `frontProxyCA` must include `tls.key` because Kamaji
  signs kubeconfigs, konnectivity and leaf certificates with those keys.
- For `serviceAccount`, any Secret type with a `tls.key` key is accepted. The
  public key is derived from the private key. `kubernetes.io/tls` is not
  required (and is unsuitable when only a key is provided, because that type
  requires `tls.crt`).

| Field | Secret keys | Use it for |
|---|---|---|
| `ca` | `tls.crt`, `tls.key` | The Kubernetes CA that signs the other certificates |
| `apiServer` | `tls.crt`, `tls.key` | The kube-apiserver serving certificate |
| `kubeletClient` | `tls.crt`, `tls.key` | The client certificate the API Server uses to reach kubelets |
| `frontProxyCA` | `tls.crt`, `tls.key` | The front proxy CA |
| `frontProxyClient` | `tls.crt`, `tls.key` | The front proxy client certificate |
| `serviceAccount` | `tls.key` | The service account signing private key |

Kamaji watches the referenced Secrets. When cert-manager (or another issuer)
renews a certificate in place, Kamaji re-reads the Secret and syncs the managed
Tenant Control Plane Secrets without a manual rotate annotation.

## Constraints

- **Chain of trust.** `apiServer` and `kubeletClient` require `ca`.
  `frontProxyClient` requires `frontProxyCA`. Leaf certificates must be signed
  by the CA you supply.
- **`certSANs` only conflicts with `apiServer`.** If you provide the API Server
  certificate yourself, `networkProfile.certSANs` is rejected: put every name
  and IP clients use into that certificate. If only the CA is provided, Kamaji
  still generates the API Server certificate and `certSANs` remains useful.
- **Same namespace.** Cross-namespace Secret references are not supported.
- **Immutable roots.** `ca`, `frontProxyCA` and `serviceAccount` cannot be
  added, removed or changed after the TenantControlPlane is created.
- **Service account key type.** The private key must be RSA.

## Example with cert-manager

The example creates a self-signed root, a CA issued from it, and the leaf
certificates signed by that CA. It uses cert-manager's default Secret keys
(`tls.crt` and `tls.key`). Replace the example names and addresses with your
own.

```yaml
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: selfsigned-root
  namespace: tenants
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: tcp-ca
  namespace: tenants
spec:
  isCA: true
  commonName: tcp-ca
  secretName: tcp-ca-cert
  privateKey:
    algorithm: RSA
    size: 2048
  issuerRef:
    name: selfsigned-root
    kind: Issuer
---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: tcp-ca-issuer
  namespace: tenants
spec:
  ca:
    secretName: tcp-ca-cert
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: tcp-apiserver
  namespace: tenants
spec:
  secretName: tcp-apiserver-cert
  commonName: kube-apiserver
  dnsNames:
    - kubernetes
    - kubernetes.default
    - kubernetes.default.svc
    - kubernetes.default.svc.cluster.local
    - tcp-example.tenants.svc
  ipAddresses:
    - 10.96.0.1
  usages:
    - server auth
  issuerRef:
    name: tcp-ca-issuer
    kind: Issuer
---
apiVersion: kamaji.clastix.io/v1alpha1
kind: TenantControlPlane
metadata:
  name: tcp-example
  namespace: tenants
spec:
  dataStore: default
  controlPlane:
    deployment:
      replicas: 2
    service:
      serviceType: ClusterIP
  kubernetes:
    version: v1.36.0
  security:
    pki:
      ca:
        secretRef:
          name: tcp-ca-cert
      apiServer:
        secretRef:
          name: tcp-apiserver-cert
```

## Renewal

When cert-manager renews a referenced Secret in place, Kamaji detects the
change, copies the new material into the managed certificate Secret, and rolls
the Tenant Control Plane. You can still force a re-read with the
`certs.kamaji.clastix.io/rotate` annotation on the **managed** target Secret
(see the [certificates lifecycle](certs-lifecycle.md) guide).

If the source Secret is reconciled without changing `tls.crt` / `tls.key`
(for example an ExternalSecret refresh that only bumps `resourceVersion`),
Kamaji leaves the managed CA Secret and TenantControlPlane status alone: it
does not enter `CertificateAuthorityRotating` and does not bump
`status.certificates.ca.lastUpdate`.

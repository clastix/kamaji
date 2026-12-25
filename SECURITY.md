# Security Policy

## Reporting a vulnerability

Report security bugs privately through GitHub:
[Report a vulnerability](https://github.com/clastix/kamaji/security/advisories/new).
Never open a public issue, pull request or discussion for them.

Include:

- the Kamaji version
- the datastore driver (etcd, PostgreSQL, MySQL or NATS)
- the `TenantControlPlane` manifest, with any secrets removed
- the steps to reproduce the bug
- the impact: what an attacker can do, and what access they need first

## What happens next

1. A [maintainer](MAINTAINERS.md) replies in the private report. We aim to do this within 5 working days.
1. If we confirm the bug, we work on a fix and keep you updated in the report.
1. Once a release with the fix is out, we publish a
   [security advisory](https://github.com/clastix/kamaji/security/advisories) and credit you, unless you ask us not to.

Please keep the details private until the advisory is published.

## Supported versions

Fixes ship in the next edge release. We don't backport them to older ones, so upgrade to get a fix.
See [Releases and Versions](https://kamaji.clastix.io/reference/versioning/) for how edge releases work.

For stable releases, contact [CLASTIX support](https://clastix.io/support/).

## Scope

We treat write access to a `TenantControlPlane` as untrusted. It should give control of that tenant and nothing more.

In scope:

- a tenant reaches the data or credentials of another tenant
- a tenant gets access to the management cluster
- write access to a `TenantControlPlane` gives more than control of that tenant

Out of scope:

- attacks that need admin access to the management cluster
- bugs in Kubernetes, etcd or kine themselves: report them to those projects

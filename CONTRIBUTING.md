# Contributing to Kamaji

Thank you for helping with Kamaji. Bug reports, features, fixes and documentation are all welcome.
Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Where to start

- **Bugs:** check the open and recently closed [issues](https://github.com/clastix/kamaji/issues), then open a new one.
  Include the Kamaji version, the steps to reproduce, any changes you made, and anything unusual about your setup.
- **Feature requests:** start in
  [Discussions](https://github.com/clastix/kamaji/discussions/categories/feature-requests).
  We open an issue once the idea is accepted.
- **Security bugs:** never open a public issue. Report them privately from the
  [Security tab](https://github.com/clastix/kamaji/security).
- **Something to work on:** look for issues labelled
  [good first issue](https://github.com/clastix/kamaji/labels/good%20first%20issue) or
  [help wanted](https://github.com/clastix/kamaji/labels/help%20wanted).

If a change needs a design document, propose it in a pull request so people can review it.
If the idea needs discussion first, use Discussions.

## Development

You need Go (the version in [go.mod](go.mod)), `make` and Docker. The end-to-end tests also need `kubectl`, `jq` and
`cfssl`. The Makefile downloads most other tools into `bin/`.

```console
$ make test                              # unit and integration tests
$ make golint                            # linter
$ make generate manifests apidoc         # after API, RBAC or webhook changes
$ make -C charts/kamaji docs             # after Helm values changes
$ make -C charts/kamaji-crds docs        # same, for the CRDs chart
$ make e2e                               # full suite on a kind cluster
$ make cleanup                           # delete that cluster
```

Commit the generated files with your change. CI fails when the manifests, API reference or chart docs are out of date.

## Pull requests

1. Make sure there is an open issue for the change, and that no other pull request already covers it.
1. Fork the repository and branch from the latest `master`.
1. Keep the change small and focused. Don't reformat code you aren't changing.
1. Add the tests and documentation the change needs.
1. Run the tests and the linter, then open the pull request and link the issue.
1. Watch the CI results and answer the review.

### Titles and commits

Pull request titles follow [Conventional Commits](https://www.conventionalcommits.org), for example
`fix(helm): honour serviceAccount.create`. CI accepts these types: `feat`, `fix`, `chore`, `docs`, `style`,
`refactor`, `perf` and `test`.

We squash every pull request into one commit. If yours has a single commit, GitHub suggests that commit's title instead
of the pull request title, so use the same format for both.

Sign off every commit with `git commit -s`. This adds a `Signed-off-by` line, which certifies that you can submit the
work under the [Developer Certificate of Origin](https://developercertificate.org).

### AI tools

You can use AI tools, but say so in the pull request. You are still the author: understand the change, test it and
answer the review yourself.

## Governance

This document lays out the guidelines under which the Kamaji project will be governed.
The goal is to make sure that the roles and responsibilities are well defined and clarify how decisions are made.

### Roles

In the context of Kamaji project, we consider the following roles:

* __Users__: everyone using Kamaji, typically willing to provide feedback by proposing features and/or filing issues.

* __Contributors__: everyone contributing code, documentation, examples, tests, and participating in feature proposals as well as design discussions.

* __Maintainers__: are responsible for engaging with and assisting contributors to iterate on the contributions until it reaches acceptable quality. Maintainers can decide whether the contributions can be accepted into the project or rejected. The current maintainers are listed in [MAINTAINERS.md](https://github.com/clastix/kamaji/blob/master/MAINTAINERS.md).

### Release Management

The release process will be governed by Maintainers.

### Roadmap Planning

Maintainers will share roadmap and release versions as milestones in GitHub [project's page](https://github.com/clastix/kamaji).

## Licensing

Kamaji is licensed under [Apache 2.0](LICENSE). We can ask you to confirm the licensing of your contribution.

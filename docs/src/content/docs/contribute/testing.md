---
title: Testing
description: Which tests to run after a change, and where to add a new one.
---

Test each behavior at the lowest level that can show it, so that the fastest tests
catch a mistake.

## What to run

| You changed | Run |
| --- | --- |
| The Supervisor | `make test-supervisor` |
| The CLI | `make test-cli` |
| The runner | `make test-runner test-harness` |
| A harness image | `make test-harness` |
| The app | `make app-lint app-test` |
| The web server in the app's image | `make app-test-server` |
| The chart | `make test-chart` |
| The documentation or a dashboard | `make test-docs` |
| How the parts work together | [`make e2e`](#end-to-end-tests) |

`make lint` checks the formatting, the linters and the generated code of
everything except the app. It needs Node.js and Rust. `make test` runs all tests
that need no cluster and no harness image, except for the app's.

Set `TESTS` to run only some tests. It is passed to `go test` or `cargo test`:

```bash
make test-supervisor TESTS='-run TestApprovals ./supervisor/internal/app'
```

If Go tests time out on a slow machine, set `GO_TEST_TIMEOUT=10m`.

Install bubblewrap for the tests of the runner. Without `bwrap` on the `PATH`, the
tests of its confinement pass without running. On Ubuntu, also allow unprivileged
user namespaces, as the
[CI workflow](https://github.com/aviary-project/aviary/blob/main/.github/workflows/ci.yml)
does.

## Where a test goes

A test is next to the code that it tests. Tests of several parts together are
elsewhere:

| You test | Add it to |
| --- | --- |
| What the API does | `supervisor/internal/app`. Its tests run whole Supervisors and play the runner. |
| The runner with a harness | `runner/tests`, with a fake harness that follows a script or with the harness images |
| What the chart renders | `test/chart` |
| What only a cluster can show | `test/e2e` |

## End-to-end tests

```bash
make e2e HARNESSES=codex
```

This installs Aviary in a new kind cluster and runs the tests, first with the
master key, and then with users who sign in and sessions that work in folders, as
in the desktop app. It deletes the cluster if they pass. After a failure, it keeps
the cluster, with its logs and its kubeconfig in `.out/e2e`. The run of a pull
request keeps the logs as an artifact.

While you work on a change, keep the cluster between the runs:

```bash
make e2e-up e2e-run HARNESSES=codex
```

`make e2e-up` creates the cluster, or installs your changes in the existing one.
`make e2e-signin` runs the tests with users who sign in, and `make e2e-down`
deletes the cluster.

`make e2e-reliability` puts load on the installation and breaks parts of it on
purpose. Pull requests do not run it. Run it in the cluster of `make e2e-up` after a
change to how sessions share the workers, or to how turns and sandboxes recover.

Without `HARNESSES=codex`, `make e2e` and `make test-harness` also build the images
in `examples/`. One of them installs Claude Code under
[Anthropic's terms](https://code.claude.com/docs/en/legal-and-compliance).

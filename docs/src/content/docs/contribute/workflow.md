---
title: Changes and releases
description: How a change gets into Aviary, and how versions and their fixes are released.
---

Changes go into one branch, `main`, through pull requests. A release is a tag.

## Pull requests

Create a branch from `main`, named after its purpose, such as `feature/fork`
or `fix/session-title`. Its [checks](./testing.md#pull-requests) run once it has
a pull request. To run them before the change is ready, open a draft.

A commit does one thing, with its tests and its documentation. Its message is
one sentence that begins with the kind of change: `feat`, `fix`, `refactor`,
`perf`, `docs`, `test`, `build` or `ci`.

```text
fix: keep the title of a session whose first message is edited
```

If each commit stands on its own, the pull request is merged with a merge
commit. Otherwise it is squashed into one. The release notes list the titles
of pull requests, so write yours for people who use Aviary.

## Releases

The images, the chart, the `aviary` command and the documentation share one
version. [Upgrades](../operate/upgrades.md) says what a minor and a patch
version may change, and [Releasing](./releasing.md) how one is published.

- **Minor versions** are tagged on `main`. Release candidates such as
  `v0.2.0-rc.1` come first, and faults in them are fixed on `main`. The last
  candidate's commit becomes `v0.2.0`, and the branch `release-0.2` starts
  there.
- **Patch versions**, such as `v0.2.1`, are tagged on that branch. A fix goes
  into `main` first, and [from there to the branch](./releasing.md#patch-a-version).
  Only the latest minor version gets patches.

A tag never moves. If a release has a fault, a patch follows.

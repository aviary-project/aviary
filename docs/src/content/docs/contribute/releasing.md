---
title: Releasing
description: How maintainers rehearse, publish and try out a release.
---

Pushing a tag makes a release. The
[release workflow](https://github.com/aviary-project/aviary/blob/main/.github/workflows/release.yml)
runs the checks on its commit, makes the images, the chart and the `aviary`
command, and tests those in new clusters. Then it drafts the release and
waits: nothing is published until a maintainer approves.
[Changes and releases](./workflow.md#releases) says which commit gets which
version.

## Rehearse

On a branch, the workflow makes and tests everything, and stops there. Run it
on `main` before you tag a version:

```bash
gh workflow run release.yml --ref main
```

## Publish

1. Push the tag:

   ```bash
   git fetch origin
   git tag v0.2.0-rc.1 origin/main
   git push origin v0.2.0-rc.1
   ```

2. Wait until the run stops at `publish`, and edit the notes of the
   [draft](https://github.com/aviary-project/aviary/releases). Begin with what
   people have to do when they upgrade.
3. Choose **Review deployments** in the run, and approve. The images get their
   tags, the chart is pushed, and the release becomes public. Unless it is a
   candidate, its documentation replaces that at https://aviary-project.dev.

If a job fails for a reason outside Aviary, run the failed jobs again. If
Aviary is at fault, fix it on `main` and tag the next candidate.

GitHub makes the package of a new image private, and the run fails, since it
pulls the images without an account. Make the package public in its settings,
and run the failed jobs again.

## From a candidate to a version

Before the first candidate, update the base images, which the Dockerfiles name
by digest. Security updates come with them.

The tests use a mock model server and a new installation. Try the rest with
the candidate:

- Follow the [quick start](../start/quick-start.md), which installs the latest
  version otherwise, with `--version 0.2.0-rc.1` for the chart, and with the
  `aviary` command and the app from the page of the candidate. Have the agent run
  a tool that needs an approval.
- Upgrade an installation of the last version that has conversations.
- Sign in to the app, with a key and with an identity provider.
- Run the [reliability tests](./testing.md#e2e).

Then tag the commit of the last candidate, and start the branch for the
patches there:

```bash
git tag v0.2.0 v0.2.0-rc.1
git branch release-0.2 v0.2.0-rc.1
git push origin release-0.2 v0.2.0
```

A patch needs no candidate: `git tag v0.2.1 origin/release-0.2`.

## Correct the documentation

A mistake in the documentation of the latest version needs no patch. Correct it
on `main`, bring the commit to the branch of the version with
`git cherry-pick -x`, and publish the pages of the branch:

```bash
gh workflow run docs.yml --ref release-0.2
```

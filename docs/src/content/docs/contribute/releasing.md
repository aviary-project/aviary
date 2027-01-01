---
title: Releasing
description: How maintainers publish a version, patch it and correct its documentation.
---

Pushing a tag starts the
[release workflow](https://github.com/aviary-project/aviary/blob/main/.github/workflows/release.yml).
It builds the images, the chart and the CLI, tests them in new clusters and drafts a
release. Nothing is published until a maintainer approves.

## Versions

The images, the chart, the CLI and the documentation share one version.
[Upgrades and maintenance](../operate/upgrades.md) says what a minor and a patch
version can change.

- **Minor versions** are tagged on `main`. Release candidates such as
  `v0.2.0-rc.1` come first, and their faults are fixed on `main`. The commit of the
  last candidate becomes `v0.2.0`, and the branch `release-0.2` starts there.
- **Patch versions**, such as `v0.2.1`, are tagged on that branch. Only the latest
  minor version gets them.

A tag never moves, even if its release has a fault.

## Before the first candidate

Update the images that Aviary is built from and installs. They are pinned by digest,
and a new build of the same version can contain security updates too.
`docker buildx imagetools inspect <image>` prints the current digest. Keep the major
version of PostgreSQL, since the next one cannot read existing data.

If you changed how a release is made, try it without a tag. On a branch, the
workflow builds and tests everything, and publishes nothing:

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

2. Wait until the run stops at `publish`, then edit the notes of the
   [draft](https://github.com/aviary-project/aviary/releases). Start with what
   people have to do when they upgrade. Pull requests have it under "Upgrade
   notes".
3. In the run, choose **Review deployments** and approve. This publishes the
   images, the chart and the release. Except for a candidate, it also updates the
   documentation at https://aviary-project.dev.

If the run fails:

- **A test failed by chance.** Open an issue for it, and run the failed jobs again.
- **CI has not passed on the commit.** Wait for it or run its failed jobs again, and
  then the failed jobs of the release.
- **Aviary has a fault.** Fix it on `main`, then tag the next candidate or patch.
- **A package is private.** GitHub makes the package of a new image or chart
  private. Make it public in its settings, and run the failed jobs again.
- **Only the documentation failed.** Publish it with
  `gh workflow run docs.yml --ref v0.2.0`.

If you find a fault after the release is public, say so at the top of its notes and
publish a patch.

## Promote a candidate

The automated tests use a mock model and a new installation. Try the rest yourself
with the candidate:

- Follow the [quick start](../start/quick-start.md) with a real model. Without
  `--version 0.2.0-rc.1`, Helm installs the latest version instead. Take the
  manifest of the app from the page of the candidate, and try its CLI too.
- Upgrade an installation of the last version that has conversations.
- Sign in to the app with a key and with an identity provider.
- Run the [reliability tests](./testing.md#end-to-end-tests).

Then tag the commit of the last candidate, and start the branch for patches there:

```bash
git tag v0.2.0 v0.2.0-rc.1
git branch release-0.2 v0.2.0-rc.1
git push origin release-0.2 v0.2.0
```

## Patch a version

Fix the fault on `main` first. Then bring the commit to the branch of the version
in a pull request:

```bash
git fetch origin
git switch --create fix/session-title-0.2 origin/release-0.2
git cherry-pick -x <commit>
git push --set-upstream origin fix/session-title-0.2
gh pr create --base release-0.2
```

After the merge, tag the branch. A patch needs no candidate:

```bash
git fetch origin
git tag v0.2.1 origin/release-0.2
git push origin v0.2.1
```

A mistake in the documentation needs no patch. Bring its correction to the branch in
the same way, then publish the pages of the branch:

```bash
gh workflow run docs.yml --ref release-0.2
```

## Build a release yourself

`make release` builds a release from your checkout. It pushes the images to your
registry and puts everything else into `.out/dist`. Its comment in the `Makefile`
says what Docker needs for it.

```bash
make release REGISTRY=registry.example.com/aviary VERSION=v0.1.0
```

To test the result like the release workflow does:

```bash
make e2e PACKAGE=.out/dist/aviary-0.1.0.tgz
make e2e-install PACKAGE=.out/dist/aviary-0.1.0.tgz
```

## GitHub settings

The workflow depends on settings that are not in the repository:

- The environment `release` has the maintainers as required reviewers, who can
  approve their own runs. Without it, the workflow drafts nothing.
- GitHub Pages is published by GitHub Actions at `aviary-project.dev`. Tags `v*` and
  branches `release-*` can deploy to the environment `github-pages`.
- Releases are immutable.
- Changes to `main` and `release-*` need a pull request with a passed check `ok`.
- Members of the organization can make packages public.

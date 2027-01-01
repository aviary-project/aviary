---
title: Releasing
description: How maintainers publish a version, try it out, patch it and correct its documentation.
---

Pushing a tag makes a release. The
[release workflow](https://github.com/aviary-project/aviary/blob/main/.github/workflows/release.yml)
makes the images, the chart and the `aviary` command of its commit, and tests those
in new clusters. If the commit has passed the
[CI](./testing.md#pull-requests), it drafts the release and waits: nothing is
published until a maintainer approves.
[Changes and releases](./workflow.md#releases) says which commit gets which
version.

## Before the first candidate

Update the images that the Dockerfiles, the chart's `files/images.yaml` and
`test/compose.yaml` name by digest. Security updates come in new versions, and also in
new builds of the same version. This prints the digest of the latest Node.js 26:

```bash
docker buildx imagetools inspect node:26-trixie-slim --format '{{.Manifest.Digest}}'
```

Keep the major version of PostgreSQL: the next one does not read the data of an
installation.

If the way to make a release has changed, try it without a tag. On a branch, the
workflow makes and tests everything, and stops there:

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
   people have to do when they upgrade, which the pull requests have under
   "Upgrade notes".
3. Choose **Review deployments** in the run, and approve. The images get their
   tags, the chart is pushed, and the release becomes public. Unless it is a
   candidate, its documentation replaces that at https://aviary-project.dev.

A run can fail for these reasons:

- **A test that passes the next time.** Open an issue for it, and run the failed
  jobs again.
- **The CI has not passed on the commit.** Wait until it has, or run its failed jobs
  again, and then those of the release.
- **A fault in Aviary.** Fix it on `main` and tag the next candidate, or the next
  patch if the tag was not of a candidate. A tag never moves.
- **A private package.** GitHub makes that of a new image or chart private, and the
  run pulls them without an account. Make it public in its settings, and run the
  failed jobs again.
- **The documentation alone.** Publish it by hand:
  `gh workflow run docs.yml --ref v0.2.0`.

If you find a fault once the release is public, say so at the top of its notes, and
publish a patch.

## From a candidate to a version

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

## Patch a version

Fix it on `main` first. Then bring the commit to the branch of the version, in a
pull request, since the notes list those:

```bash
git fetch origin
git switch --create fix/session-title-0.2 origin/release-0.2
git cherry-pick -x <commit>
git push --set-upstream origin fix/session-title-0.2
gh pr create --base release-0.2
```

Once it is merged, tag the branch. A patch needs no candidate:

```bash
git fetch origin
git tag v0.2.1 origin/release-0.2
git push origin v0.2.1
```

A mistake in the documentation needs no patch. Bring its correction to the branch in
the same way, and publish the pages of the branch:

```bash
gh workflow run docs.yml --ref release-0.2
```

## What GitHub has to have

These settings are not in the repository:

- The environment `release`, with the maintainers as required reviewers, who may
  approve their own runs. Without it, the workflow drafts nothing.
- GitHub Pages, with GitHub Actions as its source and the domain
  `aviary-project.dev`, and the environment `github-pages`, to which the tags `v*`
  and the branches `release-*` may deploy.
- Immutable releases, so that a public release and its tag stay as they are, but
  for the notes.
- Rules for `main` and `release-*`: changes come in pull requests, and their check
  `ok` has passed.
- In the organization, that members may make packages public.

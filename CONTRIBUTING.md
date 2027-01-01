# Contributing to Aviary

- **Bugs, questions and ideas:** open an
  [issue](https://github.com/aviary-project/aviary/issues).
- **Vulnerabilities:** report them [privately](SECURITY.md).
- **Fixes** to the code or the documentation: open a pull request right away.
- **Changes to what Aviary does:** open an issue first, so that we agree on the
  change before you write it.

## Make a change

1. Fork the repository, and create a branch from `main`. Name it after its purpose,
   such as `feature/fork` or `fix/session-title`.
2. Make the change. [Codebase](docs/src/content/docs/contribute/codebase.md) shows
   where things are and what a change must keep true.
   [Development](docs/src/content/docs/contribute/development.md) shows how to
   build Aviary and try your change.
3. Add a [test](docs/src/content/docs/contribute/testing.md#where-a-test-goes) that
   fails without the change. Update the [documentation](docs/README.md) if the
   behavior changes.
4. Run the [tests](docs/src/content/docs/contribute/testing.md#what-to-run) of the
   parts that you changed. The pull request runs the rest, and the linters.

A new dependency needs one of the
[allowed licenses](images/licenses/README.md). Otherwise the images do not build.

## Commit it

Each commit makes one change, with its tests and its documentation. The message is
one sentence that starts with the kind of change: `feat`, `fix`, `refactor`,
`perf`, `docs`, `test`, `build` or `ci`.

```text
fix: keep the title of a session when its first message is edited
```

## Open a pull request

The titles of pull requests become the release notes. Write yours for people who
use Aviary, as a plain sentence without `fix:` or `feat:`.

```text
Keep the title of a session when its first message is edited
```

To run the checks before the change is ready, open a draft. A maintainer reviews the
pull request, and can merge it when the check `ok` passes. If each commit stands on
its own, we keep them all. Otherwise, we squash them into one.

Contributions are under the [Apache License 2.0](LICENSE), like the rest of Aviary.

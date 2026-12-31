# Contributing to Aviary

- **Bugs, questions and ideas** go into an
  [issue](https://github.com/aviary-project/aviary/issues). Report a
  vulnerability [in private](SECURITY.md) instead.
- **Small fixes** to the code or the documentation can come as a pull request
  right away.
- **Changes to what Aviary does** begin with an issue, so that we agree on
  them before you write them.

## Open a pull request

1. Fork the repository, and create a branch from `main`.
2. Make the change.
   [Development environment](docs/src/content/docs/contribute/development.md)
   lists the tools that you need, and shows how to run Aviary in a local
   cluster.
3. Add a [test](docs/src/content/docs/contribute/testing.md) that fails
   without the change, and update the
   [documentation](docs/src/content/docs/contribute/documentation.md).
4. Run `make lint test`, and `make app-lint app-test` if you changed the app. For
   the documentation alone, `make test-docs` is enough.
5. Open the pull request.

[Changes and releases](docs/src/content/docs/contribute/workflow.md) tells how
it is merged and released. For a map of the repository, see
[Contributing](docs/src/content/docs/contribute/overview.md#the-repository).

Contributions are under the [Apache License 2.0](LICENSE), like the rest of
Aviary.

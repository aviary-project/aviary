# Documentation

The pages of https://aviary-project.dev are the Markdown files in
[`src/content/docs`](src/content/docs). [Starlight](https://starlight.astro.build)
builds them into the site. Each section serves one kind of reader:

| Section | Reader |
| --- | --- |
| [`start/`](src/content/docs/start/overview.md) | Everyone who wants to know what Aviary is and try it |
| [`use/`](src/content/docs/use/conversations.md) | People who work with agents in the app or with the CLI |
| [`build/`](src/content/docs/build/call-an-agent.md) | Developers who call agents from their own software |
| [`operate/`](src/content/docs/operate/architecture.md) | Platform engineers who run Aviary for an organization |
| [`contribute/`](src/content/docs/contribute/codebase.md) | People who change Aviary |
| [`reference/`](src/content/docs/reference/api/overview.md) | Anyone who looks something up |

## Edit a page

From the root of the repository, this serves the site and reloads a page when you
save it:

```bash
make docs-dev
```

- Start a page with a title, a description, and one or two sentences about the
  subject. Do not list the contents of the page in the description.
- Add a new page to the sidebar in `astro.config.mjs`.
- Link to other pages by the relative paths of their files, so that the links also
  work on GitHub.
- Use plain Markdown. Only the home page has components.
- Draw diagrams as SVG files with light and dark colors, like those in
  `src/assets/diagrams`.

A change on `main` reaches the site with the next version, or earlier as a
[correction](src/content/docs/contribute/releasing.md#patch-a-version).

## Write

1. Write only what the reader needs to decide or to act. Delete a sentence if nobody
   would make a mistake, lose something or get stuck without it.
2. Always say what cannot be undone, what data is lost and what opens a security
   hole.
3. Leave out what the screen, `--help` or an error message shows.
4. Say what happens, not how the code does it. Only `contribute/` names packages.
5. State each fact on one page, and link to it from the others. The README, the home
   page and the overview state no rules.
6. Put limits, defaults and validation rules into the reference.
7. Do not list what can grow. Write "what a space holds" instead of the kinds.
8. Say who can do what only in the [roles](src/content/docs/operate/spaces.md#roles)
   and the [permissions of the API](src/content/docs/reference/api/overview.md#permissions).
9. In a table, give each value, field or flag its own row, or group a few that belong
   together. Keep a cell under about 25 words.
10. Use short sentences in the present tense, without history or plans.

## Check

```bash
make test-docs
```

This checks the links between the pages, and those from the READMEs and
`CONTRIBUTING.md` into the site. It also compares the requests, the metrics, the
chart's values and the resource fields in the reference with the code.

No test checks the flags of the CLI in the examples, or finds a sentence that is out of
date. After a change of behavior, search the pages for the old description.

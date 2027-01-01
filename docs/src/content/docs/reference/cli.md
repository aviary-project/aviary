---
title: CLI reference
description: How the aviary command finds the API, your credential and the space, and what its commands do.
---

`aviary help <command>` prints the flags of a command. To install the CLI and sign in,
see [Command line](../use/command-line.md).

## Find the API

The CLI uses the first of these:

1. The address in `--server`, such as `https://aviary.example.com`.
2. The address in the environment variable `AVIARY_SERVER`.
3. The cluster of your kubeconfig. The CLI forwards a local port to a Supervisor
   there, like `kubectl port-forward`. `--kubeconfig`, `--context` and `--namespace`
   select the installation. The default namespace is `aviary-system`.

## Credentials

The CLI sends the token or the key in the first of these files:

1. The file in `--token-file`.
2. The file in the environment variable `AVIARY_TOKEN_FILE`.
3. `~/.config/aviary/token`.

`aviary login` saves a token there, and a refresh token in a second file that ends in
`.refresh`. The CLI renews the token before it expires. `aviary login --key` saves a
key or a personal token instead, and `aviary logout` deletes the files.

If you give no address and no token file, and the installation has no identity
provider, the CLI sends the [master key](../operate/sign-in.md#master-key). It reads
the key from the cluster with your kubeconfig. A key in the default file comes first.

## Spaces

Commands work in the space in `--space`, or else in the environment variable
`AVIARY_SPACE`, or else in `default`. They take resources by their name in the space,
and sessions by their ID.

## Output

`--output` is `table`, `json` or `yaml`. JSON and YAML have the fields of the
[API](./api/overview.md).

Without `--output`, commands that create or rotate a key or a token print only the
secret. It expires after 90 days, unless you set `--expires`. Nothing shows it again,
so redirect it to a file:

```bash
aviary keys create slack-bot --role user > slack-bot.key
```

`aviary shell` exits with the exit code of the command that it ran. All other
commands exit with `0`, or with `1` after an error, such as a turn that failed.
`aviary chat` also exits with `0` if the turn was cancelled, or if it waits for an
approval that nobody gave.

## Files

With `--filename`, `create` and `update` read a resource from a YAML or JSON file, or
from standard input if the name is `-`. `get` prints such a file:

```bash
aviary agents get helper --output yaml > helper.yaml
```

```bash
aviary agents update helper --filename helper.yaml
```

- The file replaces the whole resource. Without a file, `update` changes only what
  its flags set.
- If you give a file and flags, the flags override the file.
- If the file has `updated_at`, the update fails when the resource has changed since
  then, also by your own last update. Get the file again, or remove `updated_at` to
  overwrite all changes.

## Keys and headers

`aviary providers` and `aviary mcp` take the headers of requests in these forms.
`aviary providers` also takes a key:

| Flag | Value |
| --- | --- |
| `--api-key-file FILE`, `--header-file NAME=FILE` | A secret, read from a file. Aviary encrypts it. |
| `--api-key-ref STORE/KEY`, `--header-ref NAME=STORE/KEY` | A key of a [secret store](../operate/secrets.md#secret-stores) of the space. |
| `--header NAME=VALUE` | Plain text. Editors of the space can read it. |
| `--user-token` | The [token of the person](../operate/secrets.md#user-tokens) who sent the turn, instead of a key. |

## Commands

`members`, `keys`, `secret-stores`, `providers`, `mcp`, `sandboxes` and `agents` have
the commands `list`, `get`, `create`, `update` and `delete`.

| Command | Does |
| --- | --- |
| `aviary spaces` | Creates, lists and deletes [spaces](../operate/spaces.md). |
| `aviary members` | Gives people and groups [roles in a space](../operate/spaces.md#add-members). |
| `aviary keys` | Manages and rotates the [keys of a space](../operate/spaces.md#keys), and finds keys in all spaces. |
| `aviary tokens` | Manages your [personal tokens](../operate/spaces.md#personal-tokens), and finds everyone's. |
| `aviary secret-stores` | Registers and checks [secret stores](../operate/secrets.md#secret-stores). |
| `aviary providers` | Registers [model providers](../use/model-providers.md). |
| `aviary mcp` | Registers [MCP servers](../use/mcp-servers.md). |
| `aviary sandboxes` | Defines [sandboxes](../use/agents.md#choose-a-sandbox). |
| `aviary agents` | Registers [agents](../use/agents.md). |
| `aviary chat` | [Talks to an agent](../use/command-line.md#talk-to-an-agent). |
| `aviary sessions` | Lists, titles and ends [sessions](../use/conversations.md), and resizes and restarts their sandboxes. |
| `aviary sessions read` | Prints a [turn](./api/turns.md) as JSON, or one of its [long values](./api/turns.md#long-values). |
| `aviary shell` | Opens a [shell in a session's sandbox](../use/command-line.md#work-in-a-sandbox), or runs a command there. |
| `aviary cp` | Copies files out of a session's sandbox. |
| `aviary tui` | Opens the [terminal UI](../use/command-line.md#terminal-ui). |
| `aviary audit` | Shows the [audit log](../operate/observability.md#audit-log) of a space, or of all spaces. |
| `aviary login`, `aviary logout` | Saves a credential, or deletes it. |
| `aviary whoami` | Shows who you are to the API, with your roles. |
| `aviary completion` | Prints a completion script for your shell. |

An empty size gives a session the size of its agent's sandbox again:

```bash
aviary sessions resize <session> --memory=
```

---
title: CLI
description: The aviary command, which registers agents and talks to them.
---

`aviary` registers the model providers, MCP servers, sandboxes and agents of an
installation, lists and ends their sessions, and talks to the agents. The
[latest release](https://github.com/aviary-project/aviary/releases/latest) has it
for Linux, macOS and Windows. Copied onto the `PATH` as `kubectl-aviary`, it is
also `kubectl aviary`.

## Reaching the API

The command reaches the API at `--server`, or at `AVIARY_SERVER`, such as
`https://aviary.example.com`. Without either, it forwards a local port to a
Supervisor of the cluster that the kubeconfig names, as
`kubectl port-forward` does: `--kubeconfig`, `--context` and `--namespace`
(`-n`, `aviary-system` by default) say where.

The command sends the [token or the key](../operate/sign-in.md) in the file at
`--token-file`, or at `AVIARY_TOKEN_FILE`, or else in `~/.config/aviary/token`
if it exists. `aviary login` writes the file, with a refresh token next to it,
with which the command renews the token before it expires and when the API
refuses it, or with `--key` a key or a personal token. The command reads the file for each request, so that a tool that
renews the token can rewrite it.

If the installation has no identity provider, and the command reaches it with
your kubeconfig, it reads a [master key](../operate/sign-in.md#master-keys) from
the cluster and sends that. It then ignores an identity provider's token that is
left in the default file.

## Naming things

Commands take what a space has by its name in the space, and a session by its
ID.

## Spaces

`--space`, or `AVIARY_SPACE`, names the space that commands work in. Without
either, it is `default`.

## Output

`--output` (`-o`) is `table`, the default, `json` or `yaml`. JSON and YAML
show the API's fields.

## Commands

| Command | Does |
| --- | --- |
| `aviary spaces list`, `create`, `delete` | Lists the [spaces](../operate/spaces.md) that you see, with your role in each, creates one, or deletes one with all that is in it. |
| `aviary members list`, `get`, `create`, `update`, `delete` | Decides [who uses the space](../operate/spaces.md#who-uses-a-space). A member's name is `users/` with a user name or `groups/` with a group. `create` and `update` take `--role`. |
| `aviary keys list`, `get`, `create`, `update`, `rotate`, `delete`, `find` | Makes the [keys](../operate/sign-in.md#keys-of-a-space) of the space. `create` and `rotate` write the key to the standard output. `delete` revokes it. `find [<text>]` lists the keys of all spaces with the text in their names, or that begin with it. |
| `aviary secret-stores list`, `get`, `create`, `update`, `delete`, `check` | Registers the [secret stores](../operate/spaces.md#secret-stores) of the space. `create` and `update` take `--address`, `--mount`, `--path` and `--token-file`. |
| `aviary providers list`, `get`, `create`, `update`, `delete` | Registers [model providers](../use/model-providers.md). |
| `aviary mcp list`, `get`, `create`, `update`, `delete` | Registers [MCP servers](../use/mcp-servers.md). |
| `aviary sandboxes list`, `get`, `create`, `update`, `delete` | Defines the [sandboxes](../use/agents.md#sandboxes) of the space, beside the installation's built-in ones. |
| `aviary agents list`, `get`, `create`, `update`, `delete` | Registers [agents](../use/agents.md). |
| `aviary audit` | Shows [who changed what](../operate/observability.md#the-audit-log) in the space, newest first. `--kind`, repeatable, `--name` and `--search` narrow it, and `--limit` shows more than the last 20 changes. Administrators see every space with `--all-spaces`. |
| `aviary sessions list [<agent>]`, `get <session>`, `update <session>`, `delete <session>` | Lists an agent's sessions, or without one those of all agents of the space, newest first, shows one, titles one, or ends one. `list` takes `--limit`, `--before`, `--mine`, for only the sessions that you opened, and `--order active`, for those that were active last first. `update` takes `--title`. |
| `aviary sessions resize <session>`, `restart <session>` | Gives the session's [sandbox](../use/conversations.md#restart-or-resize-the-sandbox) another size, with `--cpu` and `--memory`, or restarts it. |
| `aviary sessions read <session> <seq>` | Prints the turn as JSON. To continue, pass `--after <next_item> --revision <revision>`. To write a [long value](./api/sessions.md#long-values) to standard output, use `--item <item> --at <at>` from `excerpts`. Resume with `--offset <bytes> --revision <revision>`. Add `--decode` for the bytes of a picture or another file, and redirect them to one. |
| `aviary chat <agent>` | Talks to an agent: see [Conversations](../use/conversations.md). |
| `aviary shell <session> [-- <command>…]` | Opens a shell in the session's sandbox, or runs the command there, and exits with its exit code: see [Open a shell in the sandbox](../use/conversations.md#open-a-shell-in-the-sandbox). |
| `aviary cp <session>:<path> <local>` | Copies a file or a folder out of the session's sandbox: see [Copy files out of the sandbox](../use/conversations.md#copy-files-out-of-the-sandbox). |
| `aviary tui` | Opens a [terminal UI](../use/terminal-ui.md) over the installation. |
| `aviary tokens list`, `create`, `delete`, `find` | Makes your [personal tokens](../operate/sign-in.md#personal-tokens). `create` writes the token to the standard output, and takes `--role` and `--expires`. `delete` revokes one. `find [<text>]` lists everyone's to an administrator, who revokes one with `delete --id`. |
| `aviary login` | Signs you in to the installation's identity provider and writes the token file. With `--key`, asks for a key or a personal token, or reads it from the standard input, and writes that. |
| `aviary logout` | Deletes the token file and its refresh token. |
| `aviary whoami` | Shows who the API takes you for, whether you are an administrator, your roles in spaces, and the user name and groups that give you them. |

`create` and `update` take the resource's name, and a file of its fields, in
YAML or JSON, with `-f`, or `-` for the standard input. Without `-f`, `update` changes only
what its flags give, and fails if someone else changes the resource
meanwhile. A file with `updated_at`, as `get -o yaml` writes it, replaces the
resource only if it has not changed since then.

| Flags of `keys create`, `update` and `rotate` | |
| --- | --- |
| `--role` | `user` or `editor`. |
| `--agent` | An agent that the key may use, and no other than those given. Repeatable, and replaces all of them. |
| `--all-agents` | Of `update`: the key may use all agents. |
| `--max-active-sessions` | How many of the key's sessions can be at work at once. `0` for as many as a person's. |
| `--expires` | Of `create` and `rotate`: when the key expires, after days as `90d`, which is the default, on a date as `2027-03-31`, or `never`. |
| `--end-now` | Of `rotate`: the secrets before it end at once. |

| Flags of `providers create` and `update` | |
| --- | --- |
| `--url` | The provider's base URL. |
| `--api-key-file FILE` | The key, read from the file, as a secret. |
| `--header NAME=VALUE` | A header, with its value in plain text. Repeatable. |
| `--header-file NAME=FILE` | A header, with its value read from the file, as a secret. Repeatable. |
| `--api-key-ref STORE/KEY`, `--header-ref NAME=STORE/KEY` | The key, or a header, with its value under a key of a secret store of the space. `--header-ref` is repeatable. |
| `--user-token` | The requests carry the token of the turn's sender in place of a key. |

| Flags of `mcp create` and `update` | |
| --- | --- |
| `--url` | The URL of a server over Streamable HTTP. |
| `--header NAME=VALUE`, `--header-file NAME=FILE`, `--header-ref NAME=STORE/KEY` | A header of a server at a URL, with its value in plain text, read from the file as a secret, or under a key of a secret store of the space. Repeatable. |
| `--user-token` | The requests of a server at a URL carry the token of the turn's sender. |
| `--command`, `--arg`, `--env NAME=VALUE` | The command of a server over stdio, its arguments and its environment. `--arg` and `--env` are repeatable, and replace all of them. |

| Flags of `sandboxes create` and `update` | |
| --- | --- |
| `--image` | The address of the image that has the harness, with its digest. |
| `--cpu`, `--memory` | What a sandbox may use, such as `4` and `8Gi`. |

| Flags of `agents create` and `update` | |
| --- | --- |
| `--display-name`, `--description` | What people read in place of the agent's name, and what the agent does. |
| `--sandbox` | The sandbox that the agent's sessions run in. |
| `--provider`, `--model` | The model: a provider, and the provider's name for the model. |
| `--instructions`, `--instructions-file` | The agent's instructions, or a file of them. |
| `--mcp` | An MCP server that the agent uses. Repeatable, and replaces all of them. |
| `--example` | A message with which a person may begin. Repeatable, and replaces all of them. |
| `--a2ui` | Lets the agent draw [surfaces](./api/a2a.md#surfaces) for clients that show them; `--a2ui=false` stops it. |

| Flags of `chat` | |
| --- | --- |
| `--session` | Continue the session with this ID, after showing its latest turns. |
| `--history` | How many of the session's latest turns to show when continuing it: 10 by default, and 0 for none. |
| `-m`, `--message` | Send just this message, and write the answer to the standard output. |

Keys and header values are read from files rather than taken as flags, so
that they stay out of the shell's history.

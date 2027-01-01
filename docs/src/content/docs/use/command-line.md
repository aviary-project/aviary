---
title: Command line
description: Install the aviary command, and use it to talk to agents and work in their sandboxes.
---

Use the `aviary` command to work with agents from a terminal or in scripts. The
[CLI reference](../reference/cli.md) lists what it can do.

## Install

On Linux and macOS:

```bash
system=$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fsSL "https://github.com/aviary-project/aviary/releases/latest/download/aviary_$system.tar.gz" | tar -xzf - aviary
sudo mv aviary /usr/local/bin/
```

For Windows, download the zip archive of the
[latest release](https://github.com/aviary-project/aviary/releases/latest).

## Connect and sign in

For Aviary on your own computer, there is nothing to set up. The command uses the
current context of `kubectl`, and signs in with the master key of the cluster.

For an installation in your organization, name its address and sign in:

```bash
export AVIARY_SERVER=https://aviary.example.com
aviary login
```

If you have a key or a personal token instead, use `aviary login --key`.

## Talk to an agent

```bash
aviary chat helper
```

Ctrl-C stops the agent's turn, and between turns it closes the chat. The chat prints
the ID of its session. Use it to continue later:

```bash
aviary chat helper --session <session>
```

In a script, send a single message and print the answer:

```bash
aviary chat helper --message "Explain gVisor in two sentences."
```

If you start without the app, create a space, a
[provider](./model-providers.md#add-a-provider) and an
[agent](./agents.md#create-an-agent) first. `aviary spaces create default` creates the
space that commands use unless you name another one with `--space`.

`aviary sessions list helper` lists the agent's sessions. `aviary sessions delete` ends
one, which [deletes its files](./conversations.md#end-a-session).

## Work in a sandbox

Open a shell in the sandbox of a session, or run a single command there:

```bash
aviary shell <session>
```

```bash
aviary shell <session> -- ls
```

Copy a file or a folder out of the sandbox. Paths start in the agent's working folder:

```bash
aviary cp <session>:report ./report
```

## Terminal UI

`aviary tui` opens a full-screen view of your spaces, agents and conversations. Press
`?` for a list of its keys, or enter `/help` in a conversation. To attach a file to a
message, type `@` and the path of the file.

---
title: Conversations
description: Work with an agent in a session, from the first message to the end.
---

A conversation with an agent is a **session**. Each message and the agent's work
on it is a **turn**. Every session runs in its own sandbox, with its own files.

![A conversation with an agent in the app, next to the list of sessions](../../../assets/screens/app.png)

To start a session, choose **New chat**, pick an agent and describe a task. While
the agent works, you can send further messages, which wait until its turn ends. You
can also close the app and come back later.

## Files

Attach files to a message for the agent to read. To give it files to work on, open
**Files** at the top of the session. This is the agent's working folder: you can
upload files and folders, edit them, and download the results.

## What is kept

A session goes to sleep a few minutes after its work ends, or sooner if another
session needs its place. This saves its files. Your next message wakes it, and the
agent continues where it stopped.

If the sandbox restarts, if you upgrade Aviary or if you change the agent's sandbox,
only `/home` is kept. It contains the working folder and installed packages, but not
`/tmp`.

:::caution
Nothing is saved while the agent or its background work runs. If the sandbox runs out
of memory or its computer stops, all changes since the last sleep are lost. Download
important results from time to time.
:::

## Background work

An agent can leave commands and subagents running when its turn ends, such as a long
test run. You can continue the conversation, and the agent can report results on its
own. To stop such work, open **Background** at the top of the session.

If you change the agent, stop its background work before your next message.
Otherwise the message waits for that work, and can fail.

## Approvals

Agents work in their sandbox without asking you. Some harnesses still ask in certain
cases, for example before they carry out a plan. The turn then waits until you choose
one of the options.

## Edit a message

You can change one of your earlier messages and send it again. The agent forgets that
message and everything after it, and its background work ends. Its files are not
reset.

A message without a pencil cannot be changed, for example because the agent has
summarized the conversation since.

:::caution
You cannot undo an edit. To keep the old conversation, fork the session instead.
:::

## Fork a session

To try something else without changing a session, choose **Fork** below an answer. The
new session has the conversation up to that answer, and a copy of the files in `/home`
as they are now.

If you cannot fork a session, stop its background work first.

## Work in the sandbox

Open **Terminal** at the top of the session for a shell on the agent's files. It has
its own `/tmp` and network, so it does not reach servers that the agent started.
Everything that you start there ends with the shell.

`npm`, `pip` and `git` over HTTPS reach the network from there, but `ssh` does not.

If the agent needs more CPU or memory, open **Session** and resize the sandbox. The
restart that applies the new size ends background work and terminals.

## End a session

Sessions stay until you end them, unless your installation ends idle ones. In the
session's menu, choose **End session**. If a turn runs, stop it first.

:::caution
This deletes the sandbox with all its files, and stops background work. You cannot
undo it. Download the files that you still need first.
:::

You can still read the conversation. To delete that too, choose **Delete** in the menu
of the ended session.

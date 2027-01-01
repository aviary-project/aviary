---
title: Surfaces
description: How agents draw charts, tables and forms over A2A, and how clients show and answer them.
---

An agent with [`a2ui`](./registry.md#agents) can draw surfaces, such as
charts, tables and forms, in [A2UI](https://a2ui.org) 1.0. They come over
[A2A](./a2a.md), in the format of the
[A2A extension of A2UI](https://github.com/a2ui-project/a2ui/blob/main/specification/v1_0/extensions/a2a/docs/a2ui_extension_specification.md).
The catalog of their components is `urn:aviary:a2ui:v1`, defined in
[`catalog.json`](https://github.com/aviary-project/aviary/blob/main/runner/a2ui/catalog.json).

## Ask for surfaces

An agent draws only for clients that show this catalog. Say so in the
`metadata` of every message:

```json
{"a2uiRendererCapabilities": {"1.0": {"supportedCatalogIds": ["urn:aviary:a2ui:v1"]}}}
```

Otherwise the agent answers in text. It also cannot draw while the session has
[background work](./background-work.md).

## Read surfaces

A part with the `mediaType` `application/a2ui+json` contains A2UI messages:

```json
{
  "data": [
    {
      "version": "1.0",
      "createSurface": {
        "surfaceId": "mail",
        "catalogId": "urn:aviary:a2ui:v1",
        "components": [{"id": "root", "component": "TextField", "label": "Body", "value": {"@path": "/body"}}]
      }
    }
  ],
  "mediaType": "application/a2ui+json",
  "metadata": {"mimeType": "application/a2ui+json"}
}
```

Collect the surfaces of a task from its `history`, its `surfaces` artifact and
the message of its status. Each surface is in one of them. In a list of tasks,
the artifact needs `includeArtifacts`.

In a [stream](./a2a.md#streams), the message of a `statusUpdate` contains the
next A2UI message. If the agent starts to wait on a surface of the artifact,
the surface moves to the status. The artifact then contains the others, or an
empty list.

If a part has a `url` instead of `data`, the A2UI messages are at the URL. The
file `surfaces.json` lists the parts of each surface. Read all messages of a
surface before a person can press its buttons. On `410 body_gone` or
`412 changed`, read the task again.

## Answer a surface

An agent can wait on a surface until a person answers, for example on a form.
The task is then in the state `TASK_STATE_INPUT_REQUIRED`. The message of its
status contains a part that names the surface and the request:

```json
{"data": {"surface": {"id": "mail", "request": "2"}}}
```

Answer with a message to the task. Copy this part, and add a text, the
`action` of a button, or both:

```json
{
  "message": {
    "messageId": "0193a8b1-2c4d-7e91-b6a3-8f5d1c7e9a02",
    "taskId": "0193a8b0-5d2e-7c41-9f3a-2b6c8e1d4a70",
    "role": "ROLE_USER",
    "parts": [
      {"data": {"surface": {"id": "mail", "request": "2"}}},
      {
        "data": [
          {
            "version": "1.0",
            "action": {
              "name": "send",
              "surfaceId": "mail",
              "sourceComponentId": "send-button",
              "timestamp": "2026-12-01T09:00:00Z",
              "context": {"body": "Hi Kim"}
            }
          }
        ],
        "mediaType": "application/a2ui+json"
      }
    ],
    "metadata": {
      "a2uiRendererDataModel": {"version": "1.0", "surfaces": {"mail": {"body": "Hi Kim"}}}
    }
  }
}
```

- The agent gets the text, and the `name` and `context` of the action. Without
  a text, the `name` is the text.
- `a2uiRendererDataModel` keeps what the person entered, for drawing the
  surface again. The agent does not get it.
- Each wait has a new `request`. An answer to an earlier one is refused.

The other rules are the same as for [approvals](./a2a.md#approvals).

## Press a button later

Buttons of a surface that the agent did not wait on still work after the task
has ended. Send the same `action` part in a new message to the session,
without `taskId`. Name the task of the surface, alone, in `referenceTaskIds`.
The message starts a turn, and the agent gets the action after the text.

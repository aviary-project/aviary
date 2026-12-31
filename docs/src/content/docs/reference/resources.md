---
title: Resources
description: The Kubernetes resources that declare a space and what it holds, with their fields and conditions.
---

The resources of `aviary-project.dev/v1alpha1` in a namespace with a `Space`
declare the space of the namespace's name and what it holds: see
[Declaring a space](../operate/spaces.md#declaring-a-space). A resource
declares what has its name, but for a Member, which names whom it declares.
The fields mean what those of the [API](./api/registry.md) do, with the same
limits, and those that are not marked as optional are required.

`kubectl get aviary` lists the resources of all kinds.

## Space

```yaml
metadata:
  name: space # always
spec:
  editable: [Member, Agent, Key] # optional
```

`editable` names the kinds below that people may also
[change by hand](../operate/spaces.md#changes-by-hand), and `Key` for the space's
[keys](../operate/sign-in.md#keys-of-a-space): none of them if it is `[]`, and all
if it is left out.

`status.atespace` is the atespace of the space's sandboxes.

## Member

Declares a [member](./api/registry.md#members), who is a user or a group.

```yaml
spec:
  role: Owner # or Editor or User
  group: team-a-leads # or user: ada.kim
```

## SecretStore

Declares a [secret store](./api/registry.md#secret-stores).

```yaml
spec:
  vault:
    address: https://vault.example.com
    mount: secret # optional, and secret without it
    path: team-a/aviary
    token: # a value, not of a secret store
      secretRef: {name: vault, key: token}
```

## ModelProvider

Declares a [model provider](./api/registry.md#model-providers).

```yaml
spec:
  url: https://api.openai.com/v1
  apiKey: # optional, a value
    secretRef: {name: openai, key: api-key}
  headers: # optional, each a name with a value
    - name: openai-organization
      value: org-acme
```

`auth: UserToken` in place of `apiKey` has the requests carry the token of the
turn's sender.

## MCPServer

Declares an [MCP server](./api/registry.md#mcp-servers), over HTTP or as a
command in the sandbox.

```yaml
spec:
  http:
    url: https://mcp.example.com/mcp
    headers: # optional, each a name with a value
      - name: authorization
        storeRef: {name: vault, key: github}
```

```yaml
spec:
  stdio:
    command: uvx
    args: [mcp-server-time] # optional
    env: {TZ: Asia/Seoul} # optional
```

`auth: UserToken` beside `url`, in place of an `authorization` header, has the
requests carry the token of the turn's sender.

## Sandbox

Declares a [sandbox](./api/registry.md#sandboxes).

```yaml
spec:
  image: registry.example.com/aviary-harness-codex@sha256:…
  resources:
    limits: {cpu: "4", memory: 8Gi}
```

## Agent

Declares an [agent](./api/registry.md#agents).

```yaml
spec:
  displayName: Code reviewer # optional
  description: Reviews changes # optional
  sandbox: codex
  provider: openai
  model: gpt-5.2
  instructions: | # optional
    Review the change that you are given.
  mcpServers: [github] # optional
  a2ui: true # optional
  examples: [Review the open pull request] # optional
  look: kingfisher # optional
```

`kubectl apply` keeps a copy of the resource in an annotation of at most 256
KiB. Apply an Agent with longer instructions with `--server-side`.

## Values

A key, a token or a header's value has one of these:

| Field | The value is |
| --- | --- |
| `value` | This text, which whoever can read the resource sees. The space's editors see it too, unless it is a token. |
| `secretRef: {name, key}` | Under the key of a Secret in the namespace, which [the Supervisors must be allowed to read](../operate/spaces.md#secrets). |
| `storeRef: {name, key}` | Under the key of one of the space's secret stores. |

## Conditions

`status.conditions` has the condition `Ready`. A resource that is not ready has
the reason, and a message that says more:

| Reason | |
| --- | --- |
| `Invalid` | The installation cannot take the declaration. What the resource declared before stays in use. |
| `DependencyNotReady` | What is declared is in use, but it names something that is not there or cannot be read, or a size that no worker has. The resource becomes ready by itself once that is. |
| `NoSpace` | The namespace has no Space, so the resource declares nothing. |
| `Failed` | Something else failed. The Supervisors try again. |

A Space also has the condition `ContentReady`, whose message names the
namespace's resources that are not ready, for the reason
`DependencyNotReady`, or what no resource declares of the kinds that are not
`editable`, for the reason `Undeclared`. It does not name keys, which no resource
can declare.

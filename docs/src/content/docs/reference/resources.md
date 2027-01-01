---
title: Kubernetes resources
description: The resources that declare a space and what it holds, with their fields and conditions.
---

A `Space` resource [declares the space](../operate/gitops.md) with the name of
its namespace. The other resources in the namespace declare what the space
holds:

```yaml
apiVersion: aviary-project.dev/v1alpha1
kind: Agent
metadata:
  name: helper # the name of the agent
  namespace: team-a # the name of the space
```

The fields below mean the same as in the [API](./api/registry.md), with the
same limits. They are required unless they are marked as optional.
`kubectl get aviary` lists the resources of all kinds.

## Space

```yaml
metadata:
  name: space # always
spec:
  editable: [Agent, Key] # optional
```

`editable` names the kinds that people can also
[change by hand](../operate/gitops.md#restrict-changes-by-hand): any of the
kinds below, and `Key` for [keys](./api/keys.md#keys-of-a-space). Without the
field, they can change all kinds. With `[]`, they can change none.

`status.atespace` names the Agent Substrate atespace that holds the space's
sandboxes.

## Member

Declares a [member](./api/spaces.md#members): a user or a group. The name of
the resource does not matter.

```yaml
spec:
  role: Owner # or Editor or User
  group: team-a-leads # or user: ada.kim
```

A `user` is anyone who has the user name at the time, unlike a member that is
[added by hand](./api/spaces.md#members).

## SecretStore

Declares a [secret store](./api/registry.md#secret-stores).

```yaml
spec:
  vault:
    address: https://vault.example.com
    mount: secret # optional, this is the default
    path: team-a/aviary
    token: # a value, but not from a secret store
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

To send the [token of the turn's sender](../operate/secrets.md#user-tokens),
set `auth: UserToken` instead of `apiKey`.

## MCPServer

Declares an [MCP server](./api/registry.md#mcp-servers) at a URL, or as a
command in the sandbox.

```yaml
spec:
  http:
    url: https://mcp.example.com/mcp
    headers: # optional, each a name with a value
      - name: authorization
        storeRef: {name: vault, key: search}
```

```yaml
spec:
  stdio:
    command: uvx
    args: [mcp-server-time] # optional
    env: {TZ: Asia/Seoul} # optional
```

To send the [token of the turn's sender](../operate/secrets.md#user-tokens),
set `auth: UserToken` next to `url`, without an `authorization` header.

## Sandbox

Declares a [sandbox](./api/registry.md#sandboxes).

```yaml
spec:
  image: ghcr.io/aviary-project/aviary-harness-codex@sha256:…
  resources:
    limits: {cpu: "4", memory: 8Gi}
```

## Agent

Declares an [agent](./api/registry.md#agents).

```yaml
spec:
  displayName: Code helper # optional
  description: Answers questions about our code # optional
  sandbox: codex
  provider: openai
  model: gpt-5.2
  instructions: | # optional
    Link to the code that you talk about.
  mcpServers: [search] # optional
  a2ui: true # optional
  examples: ["Where do we check permissions?"] # optional
  look: kingfisher # optional
```

`kubectl apply` fails for resources of more than 256 KiB. Apply an Agent with
longer instructions with `--server-side`.

## Values

An API key, a token or a header has its value in one of these fields:

| Field | The value is |
| --- | --- |
| `value` | This text. Anyone who can read the resource sees it. Editors of the space see it too, unless it is a token. |
| `secretRef: {name, key}` | In a Secret of the namespace that [the Supervisors can read](../operate/gitops.md#let-aviary-read-secrets). |
| `storeRef: {name, key}` | In one of the space's [secret stores](#secretstore). |

## Conditions

`status.conditions` has the condition `Ready`. If it is `False`, its message
shows the details, and its reason is one of these. Aviary checks again by
itself.

| Reason | Meaning |
| --- | --- |
| `Invalid` | The declaration is not valid here. What the resource declared before stays in use. |
| `DependencyNotReady` | The declaration is in use, but something that it needs is missing or cannot be read. For a Member: nobody can sign in. |
| `NoSpace` | The namespace has no Space, so the resource declares nothing. |
| `Failed` | Something else failed. |

A Space also has the condition `ContentReady`. It is `False` with the reason
`DependencyNotReady` while other resources in the namespace are not ready. The
reason is `Undeclared` if the space holds something that no resource declares,
of a kind that is not `editable`. The message names what it is about, but not
keys, since no resource can declare them.

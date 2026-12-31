---
title: Spaces
description: How to create the spaces that hold agents, or declare them with all that they hold as Kubernetes resources, who uses each, its secret stores, and what deleting one deletes.
---

A space holds agents, sandboxes, model providers and MCP servers, and the
sessions of its agents. Its sessions run in an
[Agent Substrate](https://github.com/agent-substrate/substrate) atespace of
its own. An installation begins without a space.

## Creating a space

```bash
aviary spaces create team-a
```

Only [administrators](./sign-in.md#roles) create spaces, and then say
[who uses them](#who-uses-a-space).

## Declaring a space

A declared space is a namespace. The `Space` resource in it, which is always
named `space`, declares the space of the namespace's name, and the other
[resources](../reference/resources.md) there declare what the space holds:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: team-a
---
apiVersion: aviary-project.dev/v1alpha1
kind: Space
metadata:
  name: space
  namespace: team-a
spec: {}
---
apiVersion: aviary-project.dev/v1alpha1
kind: ModelProvider
metadata:
  name: openai
  namespace: team-a
spec:
  url: https://api.openai.com/v1
  apiKey:
    secretRef: {name: openai, key: api-key}
---
apiVersion: aviary-project.dev/v1alpha1
kind: Agent
metadata:
  name: reviewer
  namespace: team-a
spec:
  sandbox: codex
  provider: openai
  model: gpt-5.2
  instructions: |
    Review the change that you are given.
```

```bash
kubectl apply -f team-a.yaml
kubectl get aviary --namespace team-a
```

A resource is `Ready` once the space holds it and what it names is there, and
its status says why until then. The Space's condition `ContentReady` names the
resources that are not ready.

Changes need no restart: an agent has them from its sessions' next turns on, and
another sandbox from the [next time they wake](./upgrades.md#sandboxes).
What you delete goes at once, whoever uses it, and is back as soon as you
declare it again. Conversations are not:

:::caution
Deleting an Agent cancels its turns, ends its sessions and deletes their
sandboxes, and deleting a Space or its namespace does so for all of its agents.
This cannot be undone. A tool that prunes what is no longer in a repository
deletes them too. For the namespace, the Space and the Agents, have Argo CD ask
first with
[`Prune=confirm`](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-options/),
or annotate them with `kustomize.toolkit.fluxcd.io/prune: disabled` for Flux.
:::

What a resource declares is changed only through the resource. What you
register by hand in a declared space stays beside it, and a resource takes over
what has its name, an agent with its conversations.

Kubernetes RBAC decides who may declare what, not Aviary: a platform team can
keep Spaces and Members to itself, and let a team declare the rest in its
own namespace. Whoever may create a Space in a namespace can take over the
space of the namespace's name, if one was created by hand, with its
conversations, so give that only to the installation's administrators.

### Changes by hand

`editable` in a Space names the kinds that people may still register and
change by hand in the space. Here, only resources change its members, secret
stores, providers, MCP servers and sandboxes:

```yaml
spec:
  editable: [Agent, Key]
```

`editable: []` leaves nothing to change by hand. Without the field, or with
nothing after its colon, people may change all.

What was registered by hand before stays in use. `ContentReady` names it until
a resource declares it, or until you make its kind editable and delete it.

No resource declares a [key](./sign-in.md#keys-of-a-space), so leaving out `Key`
locks the space's keys. Those that it has go on working, and its owners can still
revoke them, but nobody makes, changes or rotates one.

To have only resources change a whole installation, put `editable: []` in every
Space and set `spaces.editable` to `false`. Nobody then creates or deletes a
space by hand, or changes what an undeclared one holds.

### Secrets

The Supervisors read no Secrets until a RoleBinding in the namespace lets
them:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: aviary-secrets
  namespace: team-a
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: aviary-secrets
subjects:
  - kind: ServiceAccount
    name: aviary-supervisor
    namespace: aviary-system
```

The chart's ClusterRole `aviary-secrets` covers every Secret of the
namespace, and whoever can change a ModelProvider, an MCPServer or a
SecretStore there can have any of them sent to an address of their own. To let
the Supervisors read only some, bind a Role of your own that names them. A
Secret that changes takes effect within 30 seconds.

## Who uses a space

A space's members are the users and groups who
[sign in](./sign-in.md#roles), each with a role in the space. Administrators
give a new space its first owner, and its owners decide on the others:

```bash
aviary --space team-a members create groups/team-a-leads --role owner
aviary --space team-a members create groups/team-a --role user
aviary --space team-a members create users/ada.kim --role editor
```

A user added this way is one person. If the identity provider later gives the
user name to someone else, they do not get the role. Only an administrator
removes the last owner of a space.

Changes apply to the next request. Open streams and terminals end within a
minute. A turn that is running goes on, and a message that waits is cancelled when
its turn comes. If someone leaves a group at the identity provider, Aviary learns
it from their next token.

`Member` resources declare the members of a declared space, in its namespace:

```yaml
apiVersion: aviary-project.dev/v1alpha1
kind: Member
metadata:
  name: leads
  namespace: team-a
spec:
  role: Owner
  group: team-a-leads
```

A user whom a resource names is whoever has the user name at the time.
Whoever can create a Member in the namespace of a declared space can make
themselves its owner.

## Secret stores

A space can keep the keys and header values of its providers and MCP
servers in a Vault or OpenBao server, as the keys of a secret in a KV version
2 secrets engine. An editor registers the secret as a secret store of the
space, with a token that reads it:

```bash
aviary --space team-a secret-stores create vault \
  --address https://vault.example.com --path team-a/aviary --token-file ./token
aviary --space team-a providers create openai \
  --url https://api.openai.com/v1 --api-key-ref vault/openai
```

`aviary secret-stores check` tells whether the store can be read and has the
keys that the space's values name. The Supervisors keep what they read for 30
seconds, so a changed value takes effect within that time. While a store does
not answer, they go on with what they read last.

A [`SecretStore`](../reference/resources.md#secretstore) resource declares a
store of a declared space, with its token in a Secret of the namespace.

:::caution
An editor of the space can send any value of a store to any endpoint, by
naming its key in a provider at that endpoint. Use a token that reads only the
space's secret.
:::

## What is in a space

Providers, MCP servers, [sandboxes](../use/agents.md#sandboxes) and agents
are registered in a space, by names of their own there: the path names it in the
API, and `--space` in the `aviary` command, which takes `default` without it. An
agent names the sandbox, the provider and the MCP servers that it uses, and its
turns look them up in its space.

## Deleting a space

`aviary spaces delete` deletes a space, and deleting its Space or its
namespace deletes a declared one. Everything in it goes: the Supervisors
cancel the running turns, end the sessions and delete their sandboxes,
delete the agents, sandboxes, providers and MCP servers, revoke the keys, and
then delete the atespace.
This cannot be undone.

In a new cluster that continues with the database and the
[encryption keys](./installation.md#encryption-keys) of another, the spaces
are still there with what is in them. Until you declare them again, they are
changed and deleted by hand, unless `spaces.editable` is `false`. What you then
leave out goes, but for agents, which stay and are managed by hand.

Uninstalling the chart keeps the definitions of the resources, so
uninstalling does not delete spaces. To delete them as well, do that first:
without a Supervisor, a deleted Space or Agent stays until you remove its
finalizers, and so does its namespace.

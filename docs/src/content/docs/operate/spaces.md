---
title: Spaces
description: How to create the spaces that hold agents or declare them with Space resources, who uses each, its secret store, and what deleting one deletes.
---

A space holds agents, model providers and MCP servers, and the sessions of
its agents. Each space's sandboxes run in an
[Agent Substrate](https://github.com/agent-substrate/substrate) atespace of
its own. An installation begins without a space.

## Creating a space

```bash
aviary spaces create team-a
```

Where callers [sign in](./sign-in.md#roles), only administrators create
spaces, and then say [who uses them](#who-uses-a-space).

## Declaring a space

A declared space is a namespace. The `Space` resource in it, which is always
named `space`, declares the space of the namespace's name:

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: team-a
---
apiVersion: aviary.io/v1alpha1
kind: Space
metadata:
  name: space
  namespace: team-a
spec: {}
```

```bash
kubectl apply -f team-a.yaml
kubectl get spaces --all-namespaces
```

The Supervisors create the space and its atespace, and set the Space's
condition `Ready`. If there is a space of the name already, the Space takes
it over with all that is in it. A declared space is deleted only through its
Space.

Kubernetes RBAC on `spaces.aviary.io` decides who may declare and delete
spaces, not Aviary. Whoever may create a Space in a namespace can take over
the space of the namespace's name, if one was created by hand, with its
conversations, so give that only to the installation's administrators.
To have all spaces declared, set `spaces.editable` to `false`: nobody can
create or delete one by hand then.

## Who uses a space

Where callers [sign in](./sign-in.md#roles), a space's access rules name its
editors and members by the claims of their tokens. Administrators name the
editors, and those the members:

```bash
aviary --space team-a access-rules create leads --role editor --claim groups --value team-a-leads
aviary --space team-a access-rules create team --role member --claim groups --value team-a
```

`AccessRule` resources declare the rules of a declared space, in its
namespace:

```yaml
apiVersion: aviary.io/v1alpha1
kind: AccessRule
metadata:
  name: leads
  namespace: team-a
spec:
  role: Editor
  claim: groups
  values: [team-a-leads]
```

A declared rule is changed only through its resource, and takes over a rule
of its name that was made by hand. Changes apply to the next request.

Kubernetes RBAC on `accessrules.aviary.io` decides who may declare rules.
Whoever can create one in the namespace of a declared space can make
themselves its editor.

## A space's secret store

A space can keep the keys and header values of its providers and MCP
servers in a Vault or OpenBao server of its own, as the keys of one secret
in a KV version 2 secrets engine. The Space names the secret, and a
Kubernetes Secret in its namespace that holds the token for reading it:

```yaml
spec:
  secretProvider:
    vault:
      address: https://vault.example.com
      mount: secret
      path: team-a/aviary
      token:
        secretRef: {name: vault, key: token}
```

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
namespace, and whoever can change the Space can have any of them sent, as the
token, to an address of their own. To let the Supervisors read only some, bind
a Role of your own that names them.

`mount` defaults to `secret`, and the token can also be given in plain text
as `token: {value: …}`. The space's providers and servers then name a value
by its key, such as
`--api-key-ref openai`. The Supervisors cache what they read for 30 seconds,
so a changed value takes effect within that time. The Space's condition
`SecretProviderReady` tells whether the store can be read, and the space's
editors can [check](../reference/api/registry.md#check-a-spaces-secret-store)
which of the keys that its values name the store has.

:::caution
An editor of the space can send any value of the secret to any endpoint, by
naming its key in a provider at that endpoint. Give each space a token that
reads only the space's secret: a broader token lets whoever can change the
Space read more by changing the path.
:::

## What is in a space

Providers, MCP servers and agents are registered in a space: `space` in the
API, `--space` in the `aviary` command, and `default` without either. An
agent's provider and MCP servers must be in the agent's space.

## Deleting a space

`aviary spaces delete` deletes a space, and deleting its Space or its
namespace deletes a declared one. Everything in it goes: the Supervisors
cancel the running turns, end the sessions and delete their sandboxes,
delete the agents, providers and MCP servers, and then delete the atespace.
This cannot be undone.

In a new cluster that continues with the database of another, the spaces
are still there, with their access rules. Until you declare them again, they
have no secret store, and are changed and deleted by hand.

Uninstalling the chart keeps the `Space` definition, so uninstalling does not
delete spaces. To delete them as well, do that first: without a Supervisor, a
deleted Space stays until you remove its finalizers, and so does its
namespace.

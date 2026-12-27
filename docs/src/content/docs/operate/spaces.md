---
title: Spaces
description: How to create the spaces that hold agents or declare them with Space resources, who uses each, its secret stores, and what deleting one deletes.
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

A `SecretStore` resource declares a store of a declared space, with its token
in a Kubernetes Secret of the namespace:

```yaml
apiVersion: aviary.io/v1alpha1
kind: SecretStore
metadata:
  name: vault
  namespace: team-a
spec:
  vault:
    address: https://vault.example.com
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
namespace, and whoever can change a SecretStore there can have any of them
sent, as the token, to an address of their own. To let the Supervisors read
only some, bind a Role of your own that names them.

The condition `Ready` of a SecretStore tells whether the store can be read.

:::caution
An editor of the space can send any value of a store to any endpoint, by
naming its key in a provider at that endpoint. Use a token that reads only the
space's secret.
:::

## What is in a space

Providers, MCP servers and agents are registered in a space, by names of
their own there: the path names it in the API, and `--space` in the `aviary`
command, which takes `default` without it. An agent names the provider and the
MCP servers that it uses, and its turns look them up in its space.

## Deleting a space

`aviary spaces delete` deletes a space, and deleting its Space or its
namespace deletes a declared one. Everything in it goes: the Supervisors
cancel the running turns, end the sessions and delete their sandboxes,
delete the agents, providers and MCP servers, and then delete the atespace.
This cannot be undone.

In a new cluster that continues with the database of another, the spaces
are still there with what is in them. Until you declare them again, they are
changed and deleted by hand.

Uninstalling the chart keeps the `Space` definition, so uninstalling does not
delete spaces. To delete them as well, do that first: without a Supervisor, a
deleted Space stays until you remove its finalizers, and so does its
namespace.

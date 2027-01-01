---
title: GitOps
description: Keep spaces and what they hold in Git, as Kubernetes resources.
---

You can declare [spaces](./spaces.md) and what they hold as Kubernetes resources,
keep the files in Git, and let a GitOps tool apply them. This page is about spaces.
The chart has its [own instructions](./installation.md#install-the-chart).

## Declare a space

A `Space` resource makes its namespace a space with the same name. The resource is
always named `space`. The other [resources](../reference/resources.md) in the
namespace declare what the space holds:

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
  name: helper
  namespace: team-a
spec:
  sandbox: codex
  provider: openai
  model: gpt-5.2
  instructions: |
    Answer questions about our code.
```

```bash
kubectl apply --filename team-a.yaml
kubectl get aviary --namespace team-a
```

The second command lists the resources of all kinds. A resource is `Ready` when
it is in use and nothing that it needs is missing. Otherwise, its status shows
why. The Space is `ContentReady` when everything in the namespace is ready.

If the space or the agent already exists, the resource takes it over and keeps its
sessions.

## Let Aviary read Secrets

In the example, the provider reads its key from the Secret `openai`. Aviary can
read Secrets only after you allow it with a RoleBinding in the namespace:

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

A changed Secret takes effect within a minute.

:::caution
This lets Aviary read every Secret in the namespace. Anyone who can change a
ModelProvider, an MCPServer or a SecretStore there can then send any of them to an
address of their choice. To allow only some Secrets, bind your own Role that names
them.
:::

## Protect sessions from pruning

With pruning, a GitOps tool deletes every resource that you remove from the
repository. Most of them are back when you declare them again, but sessions are
not.

:::caution
Deleting an Agent ends its sessions and deletes their sandboxes, with all files in
them. Deleting a Space or its namespace does this for all of its agents. You
cannot undo it.
:::

To prevent this, annotate the namespace, the Space and the Agents. With
`argocd.argoproj.io/sync-options: Prune=confirm,Delete=confirm`, Argo CD
[asks for confirmation](https://argo-cd.readthedocs.io/en/stable/user-guide/sync-options/)
first. With `kustomize.toolkit.fluxcd.io/prune: disabled`, Flux keeps them. Aviary
is not tested with either tool, so try this before you rely on it.

## Add members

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

Prefer groups. With `user` instead of `group`, the role follows the user name. If
your identity provider gives the name to someone else, they get the role.

## Who can declare

Kubernetes RBAC decides who can change these resources, not the roles in Aviary.
Give the rights to change Spaces and Members only to administrators of the
installation, and let each team declare everything else in its own namespace.

Anyone who can create a Space can take over a space with the same name that was
created by hand, with all its sessions. Anyone who can create or change a Member can
make themselves an owner of the space.

## Restrict changes by hand

People can also change a declared space by hand, in the app or with the CLI, except
for what a resource declares. To restrict this, list the kinds that they can still
change in `editable`:

```yaml
spec:
  editable: [Agent, Key]
```

`editable: []` allows no changes by hand. Without the field, or with nothing after
the colon, all kinds can be changed.

What people added earlier stays in use. The condition `ContentReady` of the Space
names it until you declare it. To delete it instead, first add its kind to
`editable`. The condition does not name keys: check those with `aviary keys list`.

Keys cannot be declared. Without `Key` in the list, owners can still revoke a key,
but nobody can create, change or rotate one.

To manage a whole installation this way, set
[`spaces.editable`](../reference/configuration.md#spaces) to `false` and put
`editable: []` in every Space. Nobody can then create, change or delete a space by
hand.

## Delete a declared space

```bash
kubectl delete namespace team-a
```

This ends all sessions and deletes their files, like
[deleting a space by hand](./spaces.md#delete-a-space). To keep the namespace,
delete only the Space resource.

Uninstalling Aviary does not delete declared spaces. To delete them too, do it
before you uninstall. Without a running Supervisor, a deleted Space or Agent waits
until you remove its finalizers, and its namespace waits with it.

---
title: Database and storage
description: Connect your own database, event log and object storage, and decide how long data stays.
---

Aviary keeps its data in three places:

| Store | Holds | If its data is lost |
| --- | --- | --- |
| [Database](#database) | Spaces and what they hold, conversations, and the audit log | Everything is lost. |
| [Event log](#event-log) | Live output, and encrypted [user tokens](./secrets.md#user-tokens) | Conversations are safe. Turns that need a user token fail until the person opens Aviary again. |
| [Object storage](#object-storage) | Snapshots of sleeping sandboxes, and uploaded files | Sleeping sessions cannot continue. |

By default, the chart runs all three in the cluster, with fixed passwords. This is for
evaluation only. Connect your own for everything else.

Aviary encrypts only [secrets](./secrets.md#encryption-keys) and user tokens, not
conversations and files. Turn on encryption in your own services, and restrict who can
read them and their backups.

## Database

Aviary and Agent Substrate share one PostgreSQL database, version 14 or later.

1. Download the chart, which contains two scripts:

   ```bash
   helm pull oci://ghcr.io/aviary-project/charts/aviary --version <version> --untar
   cd aviary
   ```

2. Create a database, such as `aviary`, and run both scripts in it as a superuser.
   Choose the passwords, and keep all other names:

   ```bash
   psql --dbname=aviary --set=ON_ERROR_STOP=1 --single-transaction \
     --set=substrate_schema=substrate \
     --set=substrate_owner_role=substrate_owner --set=substrate_owner_user=substrate_owner_user \
     --set=substrate_owner_password='<password>' \
     --set=substrate_readwrite_role=substrate_readwrite --set=substrate_readwrite_user=substrate_readwrite_user \
     --set=substrate_readwrite_password='<password>' \
     --file=files/substrate-setup.sql
   psql --dbname=aviary --set=ON_ERROR_STOP=1 --single-transaction \
     --set=aviary_user=aviary --set=aviary_password='<password>' \
     --file=files/aviary-setup.sql
   ```

   If your managed service gives you no superuser, use PostgreSQL 16 or later and a
   user who owns the database and can create roles. Run this before the scripts:

   ```bash
   export PGOPTIONS='-c createrole_self_grant=set,inherit'
   ```

3. Put the connection strings in two Secrets with the same name:

   ```yaml
   apiVersion: v1
   kind: Secret
   metadata:
     name: aviary-database
     namespace: aviary-system
   stringData:
     aviary: postgresql://aviary:<password>@db.example.com:5432/aviary?sslmode=require
   ---
   apiVersion: v1
   kind: Secret
   metadata:
     name: aviary-database
     namespace: ate-system
   stringData:
     substrateOwner: postgresql://substrate_owner_user:<password>@db.example.com:5432/aviary?sslmode=require
     substrateReadWrite: postgresql://substrate_readwrite_user:<password>@db.example.com:5432/aviary?sslmode=require
   ```

4. Name the Secrets in `database.external.secret`. Apply them while you
   [install the chart](./installation.md#install-the-chart), which creates the
   namespace `ate-system`.

Connect directly, or through a pooler in session mode. In transaction mode, a pooler
such as PgBouncer can break Aviary without an error.

## Event log

Put the URL of your Valkey, or Redis 6.2 or later, in a Secret, and name the Secret in
`events.external.secret`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: aviary-events
  namespace: aviary-system
stringData:
  uri: valkeys://aviary:<password>@events.example.com:6379
```

`valkeys` and `rediss` connect over TLS, `valkey` and `redis` without. The server can
run in cluster mode, but this has not been tested.

- **Turn off key eviction**, with `maxmemory-policy noeviction`. Otherwise, running
  turns can be interrupted.
- **Keep memory free.** When the log is full, the API stops. Plan for 4 MiB per turn
  that is active, or that ended within
  [`events.retentionSeconds`](../reference/configuration.md#event-log).

## Object storage

Aviary needs a bucket on Amazon S3, or on a store with the same API:

```yaml
objectStorage:
  location: s3://example-bucket/aviary/
  region: eu-west-1
```

For other stores, also set `endpoint`, and `pathStyle` if the store needs it.

Substrate and the Supervisors both need access to the bucket, in one of two ways:

- **An access key.** Put it in a Secret under `accessKeyId` and `secretAccessKey`, in
  `ate-system` and in `aviary-system`. Name the Secret in `objectStorage.secret`.
- **Cloud identities**, such as IAM roles for service accounts. Annotate the service
  accounts as in the [example values](./installation.md#example-values).

| | Substrate | Supervisors |
| --- | --- | --- |
| Service accounts | `ate-api-server` and `atelet` in `ate-system` | `aviary-supervisor` in `aviary-system` |
| Value for annotations | `substrate.serviceAccountAnnotations` | `supervisor.serviceAccountAnnotations` |
| Rights on objects | `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject`, `s3:AbortMultipartUpload` | `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject` |
| Rights on the bucket | `s3:ListBucket` | None |

- Do not let lifecycle rules delete objects. A session needs its snapshot, however long
  it sleeps.
- Every node can read and change what Substrate stores. To keep uploaded files apart,
  give them their own bucket and key in
  [`objectStorage.files`](../reference/configuration.md#object-storage).

## Snapshots

When a session goes to sleep, its sandbox is stored as a snapshot: the processes, their
memory and all files.

![A sandbox is awake on a worker, sleeps as a snapshot on its node and then in object storage, and wakes on the next message](../../../assets/diagrams/sandbox-life.svg)

- **Size the bucket** for one snapshot of every session that has not ended. Expect at
  most the memory and the files that the sandbox uses.
- **Size the disks of the nodes** for recent snapshots and the images of sandboxes, in
  `/var/lib/ate`.

## Retention

Sessions stay until someone ends them, or deletes their agent, key or space. To end
those that get no message for some time, set
[`sandbox.retentionSeconds`](../reference/configuration.md#sandboxes).

| Data | Stays until |
| --- | --- |
| Sandbox, its files and its snapshots | The session ends |
| Record of a session: messages, answers and uploaded files | Someone deletes it |
| Uploads that no message uses | `limits.unnamedFileSeconds` have passed |
| Live output in the event log | `events.retentionSeconds` have passed |
| Entries of the [audit log](./observability.md#audit-log) | `audit.retentionDays` have passed |

To delete a record, end the session first. Then choose **Delete** in the session's menu
in the app, or use the [API](../reference/api/sessions.md#end-a-session). Records can
only be deleted one by one, even if you have to delete all data of one person.

:::caution
Delete the records before you delete an agent or a space. Afterwards, no list shows
its sessions, and you need their IDs. In a deleted space, only an administrator can
still delete them.
:::

Backups, and old versions of objects in the bucket, still contain deleted data.

---
title: Secrets
description: Where Aviary keeps the keys of model providers and MCP servers, and how to encrypt and rotate them.
---

Model providers and MCP servers at a URL need credentials, such as an API key or an
authorization header. Sandboxes never hold them: the
[egress gateway](./egress.md#keys-and-headers) adds them to requests on the way
out. MCP servers that [run as a command](../use/mcp-servers.md#add-a-command) are
different: the sandbox can read their arguments and environment variables.

## Where values are kept

For each key and header, choose one of these:

| Value | Kept in | Can be read by |
| --- | --- | --- |
| Secret | Aviary's database, encrypted | Nobody |
| Plain text | Aviary's database | Editors of the space |
| [Secret store](#secret-stores) | Your Vault or OpenBao server | Anyone with access to the store |
| [Kubernetes Secret](./gitops.md#let-aviary-read-secrets) | The namespace of a declared space | Anyone who can read Secrets there |
| [User token](#user-tokens) | The event log, encrypted, until it expires | Nobody |

The CLI stores the values of `--api-key-file` and `--header-file` as secrets, and
the value of `--header` in plain text. Use plain text only for values that are not
confidential, such as a region.

## Encryption keys

Aviary encrypts secrets in its database with a key from a Kubernetes Secret. The
chart creates it with a random key, as `aviary-encryption` in the release
namespace.

:::caution
Back up this Secret together with the database. Without it, the secrets in the
database cannot be decrypted.
:::

To install Aviary on an existing database, restore the Secret first. The
Supervisors refuse to start with a different key under the same name.

To manage the Secret yourself, name it in
[`encryption.secret`](../reference/configuration.md#encryption). Each entry is
one key: 32 random bytes in base64, as `openssl rand -base64 32` prints them.

### Rotate the key

1. Add an entry with a new name and a new key to the Secret.
2. Wait about a minute for the Supervisors to read it.
3. Set `encryption.key` to the new name.

Keep the old entries. Secrets that were encrypted with them still need them.

### Replace a lost key

1. Delete the Secret.
2. Set `encryption.key` to a name that you have not used before, such as `k2`.
3. Enter every secret again.

## Secret stores

A space can keep its values in HashiCorp Vault or OpenBao, in one secret of a KV
version 2 engine. Register that secret as a store, with a token that can read it:

```bash
aviary --space team-a secret-stores create vault \
  --address https://vault.example.com --path team-a/aviary --token-file ./token
```

Aviary does not renew the token. When it expires, agents that use the store fail
until you register a new one.

Then refer to the keys of the secret as `<store>/<key>`:

```bash
aviary --space team-a providers create openai \
  --url https://api.openai.com/v1 --api-key-ref vault/openai
```

`aviary --space team-a secret-stores check vault` reports whether the store answers,
and whether it has the keys that the space refers to. A changed value takes effect
within a minute. If the store is down, Aviary can use the values that it read last,
but not after a restart.

:::caution
An editor of the space can send any value of the store to any
[allowed host](./egress.md#allowed-hosts), by referring to it in a provider. Use a
token that can read only this space's secret.
:::

## User tokens

Some endpoints know your users, such as an AI gateway with its own sign-in. They
can receive the token of the person who sent the turn instead of a shared key.
Allow the endpoint's host in the chart's values:

```yaml
auth:
  userTokenHosts:
    - https://ai-gateway.example.com
```

Anyone who runs such a host can act as the people who own these tokens, in Aviary
too. List only hosts that you trust with that.

Then register the endpoint with `--user-token`:

```bash
aviary providers create gateway --url https://ai-gateway.example.com/v1 --user-token
```

The token has to stay valid while the agent works. The app renews it as long as
it is open, so a turn can fail after its sender closes the app. Your own clients
have to do the same: any request with a newer token renews it. Give agents that work
unattended a provider with its own key.

If the app and the CLI use different clients at the identity provider, the endpoint
must accept the tokens of both. Aviary never passes on [keys](./spaces.md#keys) or
personal tokens, so programs that call it with a key cannot use such an endpoint.

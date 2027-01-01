---
title: Sign-in
description: Let people and services use Aviary with their accounts at your identity provider.
---

Aviary supports single sign-on (SSO) with your identity provider, over OpenID
Connect (OIDC). A person's user name and groups there give them
[roles in spaces](./spaces.md#roles). Until you connect a provider, Aviary accepts
only keys.

## Master key

A master key grants full administrator access. The chart creates one in the
Secret `aviary-master-key`. To print it:

```bash
kubectl --namespace aviary-system get secret aviary-master-key --output go-template='{{.data.key | base64decode | println}}'
```

Anyone who can read this Secret can administer Aviary, even after you connect an
identity provider. You can then enter the key at `/sign-in` in the app.

Each entry of the Secret is one key. The
[audit log](./observability.md#audit-log) shows which entry was used. To replace a
key:

1. Add an entry with a new name and a random value, such as
   `openssl rand -hex 32` prints.
2. Wait about a minute for the Supervisors to read it.
3. Move everyone who uses the old key to the new one, and delete the old entry.

Keep at least one entry. Without a master key, the Supervisors do not start.

To manage the Secret yourself, name it in
[`auth.masterKey.secret`](../reference/configuration.md#sign-in).

## Connect an identity provider

Name the provider and your administrators in the
[chart's values](../reference/configuration.md#change-a-value):

```yaml
auth:
  issuers:
    - name: Example # shown in the app
      url: https://idp.example.com/realms/company
      audiences: [aviary]
  admins:
    users: [ada.kim]
    groups: [aviary-admins]
```

- `url` is the issuer URL, exactly as in the `iss` claim of the provider's
  tokens. The Supervisors and people's browsers must be able to reach it.
- `audiences` lists the audiences that Aviary accepts. A token must name one of
  them in its `aud` claim.
- `admins` lists the [administrators](./spaces.md#roles) by user name or group.

Access tokens must be signed JWTs, not opaque strings. If a private authority
signed the provider's certificate, add the authority's certificates to the
issuer as [`caBundle`](../reference/configuration.md#identity-providers).

:::caution
Without `audiences`, Aviary also accepts tokens that the provider issued for
other applications. Anyone who holds such a token can then use Aviary as its
owner.
:::

## User names and groups

Aviary reads the names and groups of people from claims in their access tokens.
If your provider uses other claims than these defaults, set them in the issuer:

```yaml
claims:
  username: preferred_username
  name: name
  groups: groups
```

- Make sure that the provider adds these claims to access tokens, especially the
  groups.
- For a nested claim, give its path, such as `realm_access.roles`.
- If a token has no user name, as is common for services, Aviary uses its
  subject (`sub`).
- Groups are case-sensitive. User names are not.

`aviary whoami` shows the user name and groups that Aviary read from your token.

:::caution
Use claims that people cannot change themselves at the provider. Anyone who can
change their user name to an administrator's becomes an administrator.
:::

## Register a client

The app and the [CLI](../use/command-line.md#connect-and-sign-in) sign people in
through a client at your provider. Register one public client for both:

| Setting | Value |
| --- | --- |
| Client type | Public, without a secret |
| Grants | Authorization code with PKCE, and device authorization if the provider supports it |
| Redirect URI of the app | `https://aviary.example.com/callback` |
| Redirect URI of the CLI | `http://127.0.0.1/` at any port, if there is no device authorization |
| Allowed origin (CORS) | `https://aviary.example.com` |
| Refresh tokens | Allowed |
| Access tokens | Valid for at least five minutes, with one of your `audiences` |

Then name the client in the values:

```yaml
auth:
  cli:
    issuer: https://idp.example.com/realms/company
    clientId: aviary
```

To give the app its own client, set the environment variable `AVIARY_CLIENT_ID` in
the [manifest of the app](./installation.md#install-the-app).

The app and the CLI request the scopes in `auth.cli.scopes`, but the app leaves out
`offline_access`. If your provider issues refresh tokens only for this scope, set
`AVIARY_SCOPES` in the manifest too, such as to `openid offline_access`. Otherwise,
people must sign in to the app again each time their access token expires.

## Connect several providers

Add each provider to `auth.issuers`. Give all but one a `prefix`, such as
`partner:`. The provider's user `ada` is then `partner:ada` in Aviary, and its
groups get the prefix too. Choose a prefix that no name of the other providers
starts with. Otherwise, their users can impersonate users of this provider.

The app and the CLI sign people in with one provider only, the one in
`auth.cli.issuer`. The API accepts tokens of all of them.

## Replace a provider

Someone who signs in with a new provider is a new person to Aviary, even with the
same user name. They cannot continue their sessions, and lose the roles that
someone gave to their user name by hand. To keep both, name the old provider in
`replaces`:

```yaml
auth:
  issuers:
    - url: https://new-idp.example.com
      audiences: [aviary]
      replaces: https://idp.example.com/realms/company
```

People then continue as the person who had the same user name at the old
provider. Use `replaces` only if each user name belongs to the same person at
both. Set it before anyone signs in with the new provider, since it does not apply
to people who already did.

Administrators, groups and declared members always follow the names at the new
provider. Check who has the names of your administrators there.

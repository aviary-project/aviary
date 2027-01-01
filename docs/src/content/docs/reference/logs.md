---
title: Logs
description: The log lines to collect from an installation, and their fields.
---

The Supervisors and the egress gateway log to standard output, one JSON object per
line. These lines show who did what, and what left the sandboxes:

| Line | Container | Recognize it by |
| --- | --- | --- |
| [Request](#requests) to the API | `supervisor`, in the release namespace | `msg` is `request` |
| [Audit](#audit) entry | `supervisor` | `msg` is `audit` |
| [Connection or request](#egress-gateway) of a sandbox | `envoy` of the Deployment `atenet-egress`, in `ate-system` | `leg` is set |
| Request of a [person's command](#commands-in-sandboxes) in a sandbox | `supervisor` | `msg` is `request of a command in a sandbox` |

In the Supervisors' lines, `time` is when a request ended. In the gateway's lines, it
is when the traffic started. These fields name people and keys in all lines:

| Field | Meaning |
| --- | --- |
| `user` | The subject (`sub`) of the person at their identity provider. |
| `issuer` | The URL of that identity provider. |
| `credential` | The name of the key of a space, the personal token or the master key. |

## Requests

A Supervisor writes this line after it has answered a request.

| Field | Meaning |
| --- | --- |
| `method`, `path`, `status` | The request, and the status of the response. |
| `duration` | Nanoseconds until the response ended. |
| `caller` | `person`, `key`, `admin` for a master key, `agent` for a call from a sandbox, or `unknown`. |
| `user`, `issuer`, `credential` | The caller. For an agent, the person or the key that it acts for. |
| `space` | The space of the key. Only for keys of spaces. |
| `session`, `root` | The session of the calling agent, and the first session in its chain of calls. |
| `owner` | The ID of the session's owner, if the request is about someone else's session. |

If the API refuses a token or a key, the Supervisor also writes `credential refused`.
Its `reason` is [`token`, `key` or `app_key`](./metrics.md#refused-credentials), and
`begins` shows the first characters of a key.

## Audit

A Supervisor writes this line for each new entry of the audit log. It contains the
[fields of the entry](./api/spaces.md#audit-log), with these differences:

| Field | In the line |
| --- | --- |
| `time` | When the entry was made, instead of `at`. |
| `user`, `issuer` | The person, in addition to `by`. |
| `owner` | Only the ID of the owner. |
| `before`, `after` | `…` replaces values over 4 KiB. |

## Egress gateway

The gateway writes a line for every connection and request that it handles. Pictures in
replies and DNS lookups [do not go through it](../operate/security.md#egress). `leg`
names the kind:

| `leg` | The line is about |
| --- | --- |
| `passthrough` | An HTTPS connection that the gateway does not read. |
| `mitm` | An HTTPS request that it reads, to a model provider or an MCP server. |
| `cleartext` | A plain HTTP request. |
| `clienthello` | A connection that it refused. |

| Field | Meaning |
| --- | --- |
| `session`, `agent`, `space` | The sandbox that the traffic comes from. |
| `turn` | The turn, if no other work can have caused the traffic. |
| `user`, `issuer`, `credential` | The session owner. Sessions of a master key have none. |
| `sni` | The host name of an HTTPS connection. |
| `authority`, `method`, `path`, `status` | The request without its query, and the status of the response. |
| `duration_ms` | Milliseconds until the end. |
| `bytes_rcvd` | Bytes that the gateway received from the sandbox. |
| `bytes_sent` | Bytes that the gateway sent to the sandbox. |

Fields without a value are `null`. `turn` and the session owner are also `null` while a
person runs a command in the sandbox, and while nothing is active in the session.

The container also writes lines that are not JSON. Skip them.

When the gateway adds a [key or a header](../operate/egress.md#keys-and-headers) to a
request, a Supervisor writes `value put into a request of a sandbox`. This line names
the session, its owner, the turn, the `provider` or `mcp_server`, and the `header`. An
unknown turn is a UUID of zeros here. For a
[user token](../operate/secrets.md#user-tokens), the line is
`user's token put into a request of a sandbox`.

## Commands in sandboxes

The commands that people run in a sandbox, such as with `aviary shell`, reach the
network through a proxy. A Supervisor writes this line when one of their requests ends.
Requests that are open when the connection of the command closes have no line.

| Field | Meaning |
| --- | --- |
| `session`, `agent`, `space`, `sandbox` | Where the command runs. |
| `user`, `issuer`, `credential` | Who runs it. |
| `method` | The method of a plain HTTP request, or `CONNECT` for HTTPS. |
| `host`, `port`, `path` | The destination. `path` is only known for plain HTTP, and includes the query. |
| `address` | The IP address and port of the connection. |
| `status` | The status of the response. For HTTPS, the status of the connection. |
| `sent`, `received` | Bytes to and from the host. |
| `duration_ms` | Milliseconds until the end. |
| `error` | Why the request was refused or failed. |

For the command itself, a Supervisor writes `command opened in a sandbox` and
`command closed in a sandbox`, with the `session`, the `command` and who runs it.

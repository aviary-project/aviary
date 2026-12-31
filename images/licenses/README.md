# Licenses

`gather.sh` puts the licenses and notices of what is in an image, or in the archive of the
CLI, into it when it is built. `go.sh` and `alpine.sh` list the packages of a Go program and
of an Alpine image for it.

The directories have the licenses of packages that come without them, each as it is in the
project's source at the version that Aviary uses:

| Package | From |
| --- | --- |
| `@lit-labs/ssr-dom-shim` | [lit/lit](https://github.com/lit/lit) |
| `@openai/codex` | [openai/codex](https://github.com/openai/codex) |
| `agent-client-protocol` | [agentclientprotocol/rust-sdk](https://github.com/agentclientprotocol/rust-sdk) |
| `agent-client-protocol-schema` | [agentclientprotocol/agent-client-protocol](https://github.com/agentclientprotocol/agent-client-protocol) |
| `bubblewrap` | [containers/bubblewrap](https://github.com/containers/bubblewrap) |
| `libcap` | [libcap](https://git.kernel.org/pub/scm/libs/libcap/libcap.git) |
| `musl` | [musl](https://musl.libc.org) |
| `pcre2` | [PCRE2Project/pcre2](https://github.com/PCRE2Project/pcre2) |
| `rquickjs-core`, `rquickjs-sys` | [DelSkayn/rquickjs](https://github.com/DelSkayn/rquickjs) |
| `uv` | [astral-sh/uv](https://github.com/astral-sh/uv) |
| `zlib` | [madler/zlib](https://github.com/madler/zlib) |

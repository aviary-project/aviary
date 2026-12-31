# Licenses

These scripts put the licenses and notices of what is in an image, or in the archive of the
CLI, into it when it is built: `gather.sh` those of the packages that it is given, `go.sh`
those of a Go program, with `gather.sh`, and `alpine.sh` those of an Alpine image.

A dependency has to be under Apache-2.0, MIT, BSD, ISC, MPL-2.0 or Zlib, by the text that it
comes with. The build fails if it is not, or if there is no text. If Aviary may have the
package all the same, put its license into a directory of its name here. The list for what
is bundled into the app is in `app/vite.config.ts`. The packages of the Linux distributions
in the images are under more licenses, the GPL among them, and are not checked: their
sources are in an image of their own, `images/sources`.

These are the licenses of packages that come without them, each as it is in the project's
source at the version that Aviary uses:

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

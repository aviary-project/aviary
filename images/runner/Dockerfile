ARG DOCKER_IO=docker.io

# The A2UI agent SDK, bundled for the runner's QuickJS, and the skill that it
# writes from the agents' catalog.
FROM ${DOCKER_IO}/library/node:26.13.1-trixie-slim@sha256:e6bedef217677b276c591795e169840edd9096dbf13f29df8ef8d1856b8820bc AS a2ui
ARG NPM_CONFIG_REGISTRY
WORKDIR /src/a2ui
COPY a2ui/package.json a2ui/package-lock.json a2ui/.npmrc ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY a2ui ./
RUN npm run build

FROM ${DOCKER_IO}/library/rust:1.99.1-alpine3.24@sha256:44819b27be4c97b0e4d7203bd2e02c4820f97700211b6a37fb4c246a2de59383 AS build
ENV RUSTUP_AUTO_INSTALL=0
# Bubblewrap confines the harness and the commands that people run in the
# sandbox. It is linked statically, so that it runs in any harness image.
# With mimalloc, the compiler takes a quarter of the time that it does with
# musl's own allocator, and makes the same runner.
# DL_CDN_ALPINELINUX_ORG replaces the Alpine package server with a mirror.
ARG DL_CDN_ALPINELINUX_ORG=https://dl-cdn.alpinelinux.org
RUN sed -i "s|https://dl-cdn.alpinelinux.org|$DL_CDN_ALPINELINUX_ORG|" /etc/apk/repositories && \
    apk add --no-cache bubblewrap-static mimalloc2
# A registry that replaces crates.io, if set.
ARG CRATES_IO
RUN [ -z "$CRATES_IO" ] || cat > "$CARGO_HOME/config.toml" <<EOF
[source.crates-io]
replace-with = "mirror"
[source.mirror]
registry = "$CRATES_IO"
EOF
# The build context is the runner's crate.
WORKDIR /src
COPY . .
COPY --from=a2ui /src/a2ui/dist a2ui/dist
# The builds of all checkouts share Cargo's output. Cargo goes by the times of
# the files, and could take the runner of another checkout for this one's: the
# touch has it compile this source. The lock keeps another build from putting
# its runner there before this one is copied.
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/target,sharing=locked \
    touch src/main.rs && \
    LD_PRELOAD=/usr/lib/libmimalloc.so.2 cargo build --release --locked && \
    cp target/release/aviary-runner /aviary-runner

FROM scratch
COPY --from=build /aviary-runner /aviary-runner
COPY --from=build /usr/bin/bwrap.static /bwrap

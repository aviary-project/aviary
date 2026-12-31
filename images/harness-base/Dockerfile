ARG DOCKER_IO=docker.io
ARG GHCR_IO=ghcr.io

FROM ${GHCR_IO}/astral-sh/uv:0.13.13@sha256:b22461f453ec935bce4a4c3f81f6a0b108868936a28d19ba268187a561bb27af AS uv

FROM ${DOCKER_IO}/library/node:26.13.1-trixie-slim@sha256:e6bedef217677b276c591795e169840edd9096dbf13f29df8ef8d1856b8820bc
LABEL org.opencontainers.image.title="Aviary harness base" \
    org.opencontainers.image.description="What the harness images of Aviary are built from: Node.js, Python with uv, Git, ripgrep and jq."
# DEB_DEBIAN_ORG replaces the Debian archive with a mirror, also for the
# images built from this one. The image has no CA certificates until this
# step installs them, so apt cannot verify the certificate of a mirror here;
# it still verifies the signatures of the packages.
ARG DEB_DEBIAN_ORG=http://deb.debian.org
RUN sed --in-place "s|http://deb.debian.org|$DEB_DEBIAN_ORG|" /etc/apt/sources.list.d/debian.sources && \
    apt-get --option Acquire::https::Verify-Peer=false update && \
    apt-get --option Acquire::https::Verify-Peer=false install --yes --no-install-recommends \
        ca-certificates git jq python3 python3-pip python3-venv ripgrep && \
    rm -rf /var/lib/apt/lists/*
# uvx runs a program from a Python package as npx runs one from an npm
# package. MCP servers over stdio are often started with one of the two.
COPY --from=uv /uv /uvx /usr/local/bin/
# The build context project is the repository.
COPY --from=project LICENSE NOTICE /licenses/
COPY --from=project images/licenses/uv /licenses/uv
COPY <<EOF /licenses/README
The licenses of the Debian packages are in /usr/share/doc, each as copyright, that of
Node.js is /usr/local/LICENSE, and those of npm are in /usr/local/lib/node_modules/npm.
EOF
# The agent's user, whose home is the session volume at /home. The node user
# is removed, since its home would be inside the session home.
RUN userdel --remove node && \
    groupadd --gid 10000 agent && \
    useradd --uid 10000 --gid 10000 --home-dir /home --no-create-home agent && \
    install --owner agent --group agent --directory /home /home/workspace
# The sandbox runs as the user of its image. An image built from this one
# installs as root and ends with this line again.
USER 10000:10000

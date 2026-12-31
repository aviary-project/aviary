ARG DOCKER_IO=docker.io

FROM ${DOCKER_IO}/library/node:26.13.1-trixie-slim@sha256:e6bedef217677b276c591795e169840edd9096dbf13f29df8ef8d1856b8820bc AS build
ARG NPM_CONFIG_REGISTRY
WORKDIR /src
COPY app/package.json app/package-lock.json app/.npmrc ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY app .
RUN npm run build
# The SBOM of the image takes the bundled packages from this one. npm makes none without a version.
RUN npm pkg set version=0.0.0 && npm sbom --omit=dev --sbom-format=spdx > /app.spdx.json

FROM ${DOCKER_IO}/nginx/nginx-unprivileged:1.30.9-alpine-slim@sha256:724b24441f3c0fd23b91bfcdb046038729a8662826745c1ef6e450fea87573c9 AS server

# Alpine leaves the licenses out of its packages. DL_CDN_ALPINELINUX_ORG replaces its
# package server with a mirror. The build context project is the repository.
FROM server AS notices
USER root
ARG DL_CDN_ALPINELINUX_ORG=https://dl-cdn.alpinelinux.org
RUN --mount=type=bind,from=project,source=images/licenses,target=/gather \
    cp /lib/apk/db/installed /tmp/packages && \
    sed -i "s|https://dl-cdn.alpinelinux.org|$DL_CDN_ALPINELINUX_ORG|" /etc/apk/repositories && \
    apk add --no-cache spdx-licenses-text && sh /gather/alpine.sh /licenses/alpine /tmp/packages

# Serves the app. When the container starts, the image's entrypoint writes
# the server's configuration and the app's settings from the templates and
# the environment.
FROM server
LABEL org.opencontainers.image.title="Aviary app" \
    org.opencontainers.image.description="The web app of Aviary, in which people set up agents and talk to them."
# The API that the server passes the requests under /v1 and /a2a on to, such
# as http://aviary-supervisor.aviary-system. The app calls the API at its own
# address, so without it something in front of the server has to route
# those requests to the API.
ENV AVIARY_API=""
# The client of the identity provider with which people sign in to the app,
# if it is not the one that the API names for command-line tools.
ENV AVIARY_CLIENT_ID=""
# The scopes that the app asks for, separated by spaces, if they are not those
# that the API names for command-line tools, without offline_access.
ENV AVIARY_SCOPES=""
# AVIARY_KEY, which the image does not set, can be a master key of the installation.
# Whoever opens the app at localhost is then the administrator without signing in,
# unless the installation has identity providers.
COPY --chmod=755 images/app/19-api.envsh /docker-entrypoint.d/
COPY images/app/default.conf.template images/app/config.json.template /etc/nginx/templates/
COPY --from=build /src/dist /usr/share/nginx/html
COPY --from=project LICENSE NOTICE /licenses/
COPY --from=notices /licenses /licenses
COPY --from=build /src/dist/licenses.md /licenses/app.md
COPY --from=build /app.spdx.json /licenses/app.spdx.json

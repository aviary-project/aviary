ARG DOCKER_IO=docker.io
ARG GCR_IO=gcr.io

FROM ${DOCKER_IO}/library/golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS go

FROM go AS build
ARG GOPROXY
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY api api
COPY supervisor supervisor
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /aviary-supervisor ./supervisor

# The kubectl-ate with which aviary-supervisor substrate-keys makes Substrate's keys. The
# build context substrate is the source of the Substrate release that the chart installs.
FROM go AS kubectl-ate
WORKDIR /src
COPY --from=substrate . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -mod=vendor -trimpath -o /kubectl-ate ./cmd/kubectl-ate

# Provides what a static binary lacks: a non-root user, and the CA
# certificates for its TLS connections.
FROM ${GCR_IO}/distroless/static-debian13:nonroot@sha256:aafe993665bf6200db38a02c11a9351e782a84b6a45e7f33b6695638c88e3931
COPY --from=build /aviary-supervisor /aviary-supervisor
COPY --from=kubectl-ate /kubectl-ate /usr/local/bin/kubectl-ate
ENTRYPOINT ["/aviary-supervisor"]

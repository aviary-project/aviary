# The Substrate release's kubectl-ate, with which the chart creates
# Substrate's keys. The build context is the release's source.
ARG DOCKER_IO=docker.io
ARG GCR_IO=gcr.io

FROM ${DOCKER_IO}/library/golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -mod=vendor -trimpath -o /kubectl-ate ./cmd/kubectl-ate

# The debug variant has a shell, in which the Job runs kubectl-ate.
FROM ${GCR_IO}/distroless/static-debian13:debug-nonroot@sha256:3e7f48d714a3298b4df1a69fbc8809dd6fadd16c306838862fffc2895b168158
COPY --from=build /kubectl-ate /usr/local/bin/kubectl-ate

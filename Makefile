# Per-checkout settings: NAME=value lines in .env, which Git ignores. They
# override the environment and are exported to the commands that make runs.
ifneq ($(wildcard .env),)
include .env
export $(shell sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\) *=.*/\1/p' .env)
endif

# The public registries that images come from. Where one is unreachable, set
# it to a mirror in .env, the environment or the command line: a registry
# host with an optional path, such as mirror.example.com/docker-hub.
DOCKER_IO ?= docker.io
GCR_IO ?= gcr.io
GHCR_IO ?= ghcr.io
QUAY_IO ?= quay.io
REGISTRY_K8S_IO ?= registry.k8s.io
export DOCKER_IO GCR_IO GHCR_IO
# The Agent Substrate repository, or a mirror that serves its tag archives
# at the same paths.
SUBSTRATE_REPO ?= https://github.com/agent-substrate/substrate
# The host of gVisor's public bucket, gs://gvisor, or a mirror that serves
# the bucket at the same paths. make gvisor downloads the releases that the
# sandboxes run in from it.
STORAGE_GOOGLEAPIS_COM ?= https://storage.googleapis.com

# The release that is built, such as v0.1.0, which the programs and the chart tell.
VERSION ?= dev
export VERSION

CLUSTER ?= aviary
KIND_CONFIG ?= hack/kind/cluster.yaml
# A directory on this machine where the local cluster keeps its volumes, so
# that a new cluster continues with the last one's data. When empty, the data
# is deleted with the cluster.
DATA ?=
# The e2e runs in a cluster of its own. When make is run with an e2e target,
# every target in that run works on that cluster, which binds no host port,
# keeps no data and has a kubeconfig of its own: kind locks the kubeconfig
# that it writes, and the user's kubeconfig stays untouched.
E2E_CLUSTER ?= aviary-e2e
E2E_OUT := .out/e2e/$(E2E_CLUSTER)
E2E_KUBECONFIG := $(CURDIR)/$(E2E_OUT)/host.kubeconfig
E2E := $(filter e2e e2e-up e2e-run e2e-signin e2e-reliability e2e-logs e2e-restore e2e-install e2e-down,$(MAKECMDGOALS))
ifneq ($(E2E),)
CLUSTER := $(E2E_CLUSTER)
KIND_CONFIG := hack/kind/e2e-cluster.yaml
override DATA :=
export KUBECONFIG := $(E2E_KUBECONFIG)
endif
# A package of the chart, such as that of make release, which the e2e installs with the images
# that it has, in place of the chart and the images of this checkout.
PACKAGE ?=
KEPT := $(abspath $(patsubst ~/%,$(HOME)/%,$(DATA)))
NODE_IMAGE := $(DOCKER_IO)/kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
# The Agent Substrate release that the chart installs, and whose kubectl-ate the
# Supervisor's image has. Its source archive is verified against the checksum
# and is not kept in the repository.
SUBSTRATE := v1.1.0
SUBSTRATE_SHA256 := 3d07bf1f0aa4fb290ab1fcaa74b302f72c11cfb68d42f43892b3986f3f2384ff
SUBSTRATE_SOURCE := .out/substrate-$(SUBSTRATE).tar.gz
SUBSTRATE_OUT := .out/substrate-$(SUBSTRATE)
CHART := deploy/charts/aviary
# What make hands out: the package of the chart and the archives of the CLI, and all of a
# release.
DIST ?= .out/dist
# What make generates into the chart from the Substrate release: its
# manifests as a template, its CRDs, and its database setup script.
CHART_SUBSTRATE := $(CHART)/templates/substrate/upstream.yaml $(CHART)/files/substrate-setup.sql
# Values that name the cluster's harness and runner images in its registry,
# by digest.
HARNESS_VALUES := .out/$(CLUSTER)-harnesses.yaml
# The Go of the Supervisor's image, which also compiles the aviary command and runs the tests.
GO_IMAGE := $(DOCKER_IO)/$(shell sed -n 's/^FROM .*\/\(library\/golang[^ ]*\).*/\1/p' images/supervisor/Dockerfile)
SQLC_IMAGE := $(DOCKER_IO)/sqlc/sqlc:1.31.1@sha256:70f53171d27b2424e9358869975455a6e955a5aa8e58a998a270a6e34e525537

SUPERVISOR_IMAGE := aviary-supervisor:dev
APP_IMAGE := aviary-app:dev
MOCK_LLM_IMAGE := aviary-mock-llm:dev
RUNNER_IMAGE := aviary-runner:dev
# The A2UI agent SDK, bundled for the runner.
RUNNER_A2UI := runner/a2ui/dist/a2ui.js
# The harnesses whose images make builds, as aviary-harness-<name>:dev: that of a
# release, in images/harness-<name>, and for the tests of this checkout also the
# examples, in examples/<name>.
HARNESSES ?= codex$(if $(PACKAGE),,$(if $(E2E)$(filter test-harness,$(MAKECMDGOALS)), opencode claude-code))
HARNESS_IMAGES := $(addprefix aviary-harness-,$(addsuffix :dev,$(HARNESSES)))
HARNESS_BUILDS := $(addprefix build-harness-,$(HARNESSES))
# How many images are built at a time. A build can take a few GiB of memory.
BUILD_JOBS ?= 1
BUILD_IMAGES = $(MAKE) $(if $(filter-out 1,$(BUILD_JOBS)),--jobs $(BUILD_JOBS) $(if $(filter output-sync,$(.FEATURES)),--output-sync=target)) HARNESSES="$(HARNESSES)"
# The system and architecture of this machine, for which make cli builds.
HOST_OS := $(shell uname -s | tr '[:upper:]' '[:lower:]')
HOST_ARCH := $(patsubst x86_64,amd64,$(patsubst aarch64,arm64,$(shell uname -m)))
# docker-bake.hcl describes the images. It takes the registry mirrors and, if set in the
# environment, the package mirrors: GOPROXY, NPM_CONFIG_REGISTRY, CRATES_IO for crates.io,
# DEB_DEBIAN_ORG for http://deb.debian.org and DL_CDN_ALPINELINUX_ORG for
# https://dl-cdn.alpinelinux.org. The argument is the registry that a release goes to. Without
# it, the images go into Docker.
BAKE = SUBSTRATE_DIR=$(SUBSTRATE_OUT)/source HARNESSES="$(HARNESSES)" REGISTRY=$(1) docker buildx bake
# With CRATES_IO, Cargo takes crates.io packages from that registry. It runs
# in runner/, whose rust-toolchain.toml names the toolchain.
CARGO := cargo$(if $(CRATES_IO), --config 'source.crates-io.replace-with="mirror"' --config 'source.mirror.registry="$(CRATES_IO)"')

KUBECTL := kubectl --context kind-$(CLUSTER)
HELM := helm --kube-context kind-$(CLUSTER)
# With DATA, every node mounts DATA/volumes where the cluster makes its
# volumes. KEPT_MOUNTS adds the mount to each node of a kind configuration.
KEPT_MOUNTS := awk -v volumes='$(KEPT)/volumes' '{ print } /^  - role:/ { printf "    extraMounts:\n      - {hostPath: \"%s\", containerPath: /var/local-path-provisioner}\n", volumes }'
# The registries that have a mirror, as registry=mirror, for the cluster's
# nodes.
NODE_MIRRORS := $(filter-out docker.io=docker.io gcr.io=gcr.io ghcr.io=ghcr.io quay.io=quay.io registry.k8s.io=registry.k8s.io, \
	docker.io=$(DOCKER_IO) gcr.io=$(GCR_IO) ghcr.io=$(GHCR_IO) quay.io=$(QUAY_IO) registry.k8s.io=$(REGISTRY_K8S_IO))

# The directories of the Go module that hold packages.
GO_DIRS := api cli supervisor test
GO_PACKAGES := $(addprefix ./,$(addsuffix /...,$(GO_DIRS)))
# Runs Go in a container, so the host needs no Go toolchain. The argument is
# extra docker options. The aviary-go volume caches modules and builds, and
# GOPROXY is passed on from the environment.
IN_GO = docker run --rm --user $$(id -u):$$(id -g) --env HOME=/tmp --env GOCACHE=/go/cache --env GOPROXY \
	--volume aviary-go:/go --volume $(CURDIR):/src --workdir /src $(1) $(GO_IMAGE)
GO = $(call IN_GO,$(1)) go
# How long the tests of a package may take: longer on a machine with few CPUs.
GO_TEST_TIMEOUT ?= 2m
GO_TEST := test -race -shuffle=on -count=1 -timeout $(GO_TEST_TIMEOUT)
SQLC := docker run --rm --user $$(id -u):$$(id -g) \
	--volume $(CURDIR)/supervisor:/src --workdir /src $(SQLC_IMAGE)
RENDER := helm template aviary .out/chart/aviary-0.0.0-test.tgz --namespace aviary-system
# A number for this checkout. The services that its tests start are named
# with it, so that checkouts on one machine can run their tests at the same
# time.
CHECKOUT := $(shell pwd -P | cksum | cut -d ' ' -f 1)
SERVICES := docker compose --file test/compose.yaml --project-name aviary-test-supervisor-$(CHECKOUT)
IN_SERVICES := --network aviary-test-supervisor-$(CHECKOUT)_default \
	--env AVIARY_TEST_POSTGRES_URL=postgres://postgres:test@database:5432/postgres \
	--env AVIARY_TEST_VALKEY_URL=valkey://default:test@events-valkey:6379 \
	--env AVIARY_TEST_REDIS_URL=redis://default:test@events-redis:6379 \
	--env AVIARY_TEST_OPENBAO_URL=http://secrets-openbao:8200

# The server of the app's image, which the tests of the server run with the
# image's configuration, and what joins the tests to it as its API.
NGINX_IMAGE = $(DOCKER_IO)/$(shell sed -n 's/^FROM [^/]*\/\(nginx[^ ]*\).*/\1/p' images/app/Dockerfile)
APP_SERVERS = NGINX_IMAGE=$(NGINX_IMAGE) docker compose --file test/app/compose.yaml --project-name aviary-test-app-$(CHECKOUT)
AMONG_APP_SERVERS := --network aviary-test-app-$(CHECKOUT)_default --env AVIARY_TEST_APP=1 --network-alias api.test

.PHONY: sqlc lint test test-supervisor test-cli test-mock-llm test-chart test-images test-runner test-harness test-docs docs docs-dev app app-image app-dev app-lint app-test app-test-server cli cli-archive cli-archives chart cluster-up cluster-stop cluster-start cluster-down build build-supervisor build-runner build-mock-llm build-harness-base $(HARNESS_BUILDS) images release deploy space gvisor keycloak openbao headlamp grafana e2e e2e-up e2e-build e2e-run e2e-signin e2e-reliability e2e-install e2e-logs e2e-restore e2e-down

# Generates the Go code of the SQL queries. Run it after changing a query or
# a migration.
sqlc:
	$(SQLC) generate

# Checks formatting, runs the linters, and checks that the generated code is
# up to date.
lint: docs/node_modules/.package-lock.json $(RUNNER_A2UI)
	@files=$$($(call IN_GO) gofmt -l $(GO_DIRS)) || exit 1; \
		[ -z "$$files" ] || { echo "gofmt would change these files:"; echo "$$files"; exit 1; }
	$(call GO) vet $(GO_PACKAGES)
	$(SQLC) diff
	cd runner && cargo fmt --check
	cd runner && $(CARGO) clippy --locked --all-targets -- --deny warnings
	cd docs && npm run lint

# Runs the tests that need no cluster, except test-harness, in parallel.
# TESTS narrows a single target, for example
# make test-supervisor TESTS='-run TestTurns ./supervisor/internal/store'
# make test-runner TESTS=cancel
test:
	$(MAKE) --jobs $(if $(filter output-sync,$(.FEATURES)),--output-sync=target) test-supervisor test-cli test-mock-llm test-chart test-images test-runner test-docs

test-runner: $(RUNNER_A2UI)
	cd runner && $(CARGO) test --locked $(TESTS)

# Tests the harness images in containers, without a cluster, against the mock
# model server. Only a few run at a time, since each harness needs a lot of
# memory. HARNESSES narrows the harnesses, for example
# make test-harness HARNESSES=codex
test-harness: $(RUNNER_A2UI)
	$(BUILD_IMAGES) build-runner build-mock-llm $(HARNESS_BUILDS)
	cd runner && AVIARY_HARNESS_IMAGES="$(HARNESS_IMAGES)" AVIARY_RUNNER_IMAGE=$(RUNNER_IMAGE) AVIARY_MODEL_IMAGE=$(MOCK_LLM_IMAGE) \
		$(CARGO) test --locked --test harness -- --ignored --test-threads 3 $(TESTS)

test-supervisor: TESTS ?= ./supervisor/...
test-supervisor:
	$(SERVICES) up --detach --wait --force-recreate
	$(call GO,$(IN_SERVICES)) $(GO_TEST) $(TESTS); \
		status=$$?; $(SERVICES) down --volumes; exit $$status

test-cli: TESTS ?= ./cli/...
test-cli:
	$(call GO) $(GO_TEST) $(TESTS)

# Builds the documentation, which checks the links between its pages, and
# checks that the reference names exactly the Supervisor's requests and
# metrics.
test-docs: TESTS ?= ./test/docs/...
test-docs: docs
	$(call GO) $(GO_TEST) $(TESTS)

test-mock-llm: TESTS ?= ./test/mock-llm/...
test-mock-llm:
	$(call GO) $(GO_TEST) $(TESTS)

# Tests the scripts with which the images are built.
test-images: TESTS ?= ./test/images/...
test-images:
	$(call GO) $(GO_TEST) $(TESTS)

# Lints the chart, packages it as that of a release, renders it without values and
# with each values file in test/chart, checks the output, and checks that invalid
# values are refused.
test-chart: TESTS ?= ./test/chart/...
test-chart: $(CHART_SUBSTRATE)
	helm lint --strict --quiet $(CHART)
	helm template aviary $(CHART) 2>&1 | grep -q 'the chart has no image aviary-supervisor of its own'
	$(MAKE) --no-print-directory chart VERSION=v0.0.0-test CHART_IMAGES=test/chart/images.yaml DIST=.out/chart
	tar --extract --gzip --to-stdout --file .out/chart/aviary-0.0.0-test.tgz aviary/files/images.yaml > .out/chart/images.yaml
	$(RENDER) > .out/chart/default.yaml
	$(RENDER) --values test/chart/set.yaml > .out/chart/set.yaml
	$(RENDER) --values test/chart/external.yaml > .out/chart/external.yaml
	$(RENDER) --set 'mirrors.docker\.io=mirror.example.com/docker-hub' --set 'mirrors.ghcr\.io=mirror.example.com:5000' > .out/chart/mirrored.yaml
	$(RENDER) --set encryption.key=k2 > .out/chart/rotated.yaml
	$(RENDER) --set egress.localhost=192.0.2.1 > .out/chart/local.yaml
	$(RENDER) --set objectStorage.store.volume.existingClaim=objects \
		--set objectStorage.store.volume.accessMode=ReadWriteMany > .out/chart/claim.yaml
	$(RENDER) --set objectStorage.files.location=s3://files/ --set objectStorage.files.region=ap-northeast-2 \
		--set objectStorage.files.accessKeyId=AKIA1111 --set objectStorage.files.secretAccessKey=another \
		> .out/chart/files.yaml
	$(RENDER) --values test/chart/credentials.yaml > .out/chart/credentials.yaml
	set -e; for each in credentials/database.external.aviary credentials/database.external.substrateOwner \
		credentials/database.external.substrateReadWrite credentials/events.external.uri credentials/objectStorage.secretAccessKey \
		credentials/objectStorage.files.secretAccessKey set/objectStorage.secretAccessKey; do \
		$(RENDER) --values test/chart/$${each%/*}.yaml --set $${each#*/}=valkey://changed > .out/chart/$${each%/*}-$${each#*/}.yaml; \
	done
	! $(RENDER) --kube-version 1.36 > /dev/null 2>&1
	! $(RENDER) --set objectStorage.files.location=gs://files/ > /dev/null 2>&1
	! $(RENDER) --set objectStorage.files.location=s3://files/ --set objectStorage.files.accessKeyId=AKIA1111 > /dev/null 2>&1
	! $(RENDER) --set objectStorage.store.volume.accessMode=ReadOnlyMany > /dev/null 2>&1
	! $(RENDER) --set sandbox.builtins.opencode.image=aviary-harness-opencode:dev > /dev/null 2>&1
	! $(RENDER) --set sandbox.builtins.another.resources.limits.cpu=1 > /dev/null 2>&1
	! $(RENDER) --set runner.image=aviary-runner:dev > /dev/null 2>&1
	! $(RENDER) --set 'mirrors.quay\.io=mirror.example.com' > /dev/null 2>&1
	! $(RENDER) --set 'mirrors.ghcr\.io=https://mirror.example.com' > /dev/null 2>&1
	! $(RENDER) --set database.external.aviary=postgresql://aviary@db.example.com/aviary > /dev/null 2>&1
	! $(RENDER) --set objectStorage.location=gs://bucket/ > /dev/null 2>&1
	! $(RENDER) --set substrate.gvisor.location=https://mirror.example.com/gvisor > /dev/null 2>&1
	! $(RENDER) --set events.retentionSeconds=0 > /dev/null 2>&1
	! $(RENDER) --set supervisor.unknown=1 > /dev/null 2>&1
	! $(RENDER) --set 'auth.issuers[0].url=idp.example.com' > /dev/null 2>&1
	$(call GO,--env AVIARY_TEST_RENDERED=/src/.out/chart) $(GO_TEST) $(TESTS)

$(SUBSTRATE_SOURCE):
	mkdir -p $(@D)
	curl --fail --silent --show-error --location --output $@.new \
		$(SUBSTRATE_REPO)/archive/refs/tags/$(SUBSTRATE).tar.gz
	openssl dgst -sha256 -r $@.new | grep -q '^$(SUBSTRATE_SHA256) ' || \
		{ echo "The checksum of $@.new is not $(SUBSTRATE_SHA256)." >&2; exit 1; }
	mv $@.new $@

$(SUBSTRATE_OUT)/source/go.mod: $(SUBSTRATE_SOURCE)
	mkdir -p $(SUBSTRATE_OUT)/source
	tar --extract --gzip -m --file $< --directory $(SUBSTRATE_OUT)/source --strip-components 1

# Generates the chart's template of Substrate and its CRDs from the release's
# manifests, which deploy/substrate/kustomization.yaml patches and
# deploy/substrate/helm.awk fills with the chart's values.
$(CHART)/templates/substrate/upstream.yaml: $(SUBSTRATE_OUT)/source/go.mod deploy/substrate/kustomization.yaml deploy/substrate/helm.awk
	rm -rf $(SUBSTRATE_OUT)/render $(CHART)/crds
	mkdir -p $(SUBSTRATE_OUT)/render/upstream $(CHART)/crds
	cp -R $(SUBSTRATE_OUT)/source/manifests/ate-install/. $(SUBSTRATE_OUT)/render/upstream
	cp deploy/substrate/kustomization.yaml $(SUBSTRATE_OUT)/render
	cp $(SUBSTRATE_OUT)/source/manifests/ate-install/generated/ate.dev_*.yaml $(CHART)/crds
	echo "# From the manifests of Agent Substrate $(SUBSTRATE), Copyright 2026 The Agent Substrate Authors," > $@.new
	echo "# licensed under the Apache License 2.0. Aviary changed them: see NOTICE." >> $@.new
	kubectl kustomize --load-restrictor LoadRestrictionsNone $(SUBSTRATE_OUT)/render | \
		awk -f deploy/substrate/helm.awk >> $@.new
	mv $@.new $@

# The release's script that prepares a database for Substrate. The chart's
# PostgreSQL runs it, and an installation runs it on its own database.
$(CHART)/files/substrate-setup.sql: $(SUBSTRATE_OUT)/source/go.mod
	cp $(SUBSTRATE_OUT)/source/pkg/postgressetup/setup.sql $@

BUILD_CLI = $(call GO,--env CGO_ENABLED=0 --env GOOS=$(HOST_OS) --env GOARCH=$(HOST_ARCH)) build -trimpath \
	-ldflags '-s -w -X aviary/cli/internal/cmd.version=$(VERSION)'

# Builds the aviary command for this machine as .out/aviary. Copied onto the
# PATH as kubectl-aviary, it is also kubectl aviary.
cli:
	$(BUILD_CLI) -o .out/aviary ./cli
	@echo "Built .out/aviary"

# Packs the aviary command, for this machine or for HOST_OS and HOST_ARCH, with the
# licenses of what it has, as .out/dist/aviary_<system>_<architecture>.tar.gz, or .zip for
# Windows.
CLI_FILES = aviary$(CLI_SUFFIX) LICENSE NOTICE licenses
ifeq ($(HOST_OS),windows)
CLI_SUFFIX := .exe
PACK_CLI = python3 -m zipfile --create /src/$(DIST)/aviary_$(HOST_OS)_$(HOST_ARCH).zip $(CLI_FILES)
else
PACK_CLI = tar --create --gzip --owner 0 --group 0 --numeric-owner --file /src/$(DIST)/aviary_$(HOST_OS)_$(HOST_ARCH).tar.gz $(CLI_FILES)
endif
cli-archive:
	rm -rf .out/cli .out/cli-vendor && mkdir -p .out/cli $(DIST)
	$(BUILD_CLI) -o .out/cli/aviary$(CLI_SUFFIX) ./cli
	cp LICENSE NOTICE .out/cli
	$(call IN_GO,--env GOOS=$(HOST_OS) --env GOARCH=$(HOST_ARCH)) sh -c 'go mod vendor -o .out/cli-vendor && \
		sh images/licenses/go.sh ./cli .out/cli-vendor .out/cli/licenses && cd .out/cli && $(PACK_CLI)'
	rm -rf .out/cli .out/cli-vendor

# Packs it for each system and architecture of a release, with the checksums of the
# archives in aviary_checksums.txt.
CLI_PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
cli-archives:
	for platform in $(CLI_PLATFORMS); do \
		$(MAKE) cli-archive HOST_OS=$${platform%/*} HOST_ARCH=$${platform#*/} || exit 1; \
	done
	$(call IN_GO) sh -c 'cd $(DIST) && sha256sum aviary_*_* > aviary_checksums.txt'

# Installs the documentation's packages at the versions in
# docs/package-lock.json.
docs/node_modules/.package-lock.json: docs/package-lock.json
	cd docs && npm ci

# Builds the documentation into docs/dist as a static site. The build fails
# on a link between pages that leads nowhere.
docs: docs/node_modules/.package-lock.json
	cd docs && ASTRO_TELEMETRY_DISABLED=1 npm run build

# Serves the documentation from docs/ at http://localhost:4321, reloading a
# page when its file is saved.
docs-dev: docs/node_modules/.package-lock.json
	cd docs && ASTRO_TELEMETRY_DISABLED=1 npm run dev

# Installs the app's packages at the versions in app/package-lock.json.
app/node_modules/.package-lock.json: app/package-lock.json
	cd app && npm ci

# Bundles the A2UI agent SDK for the runner, and writes the skill that
# teaches agents to draw from the agents' catalog.
$(RUNNER_A2UI): runner/a2ui/node_modules/.package-lock.json $(wildcard runner/a2ui/*.js runner/a2ui/*.json runner/a2ui/*.md runner/a2ui/shims/*.js)
	cd runner/a2ui && npm run build

runner/a2ui/node_modules/.package-lock.json: runner/a2ui/package-lock.json
	cd runner/a2ui && npm ci

# Serves the app from app/ at http://localhost:5173, reloading it when a file
# is saved. The app is on an example installation, or on the one at AVIARY_API:
# its app, such as that of make app at http://localhost:8082, whose server adds the
# master key, or its API. Where people sign in, AVIARY_CLIENT_ID names the app's
# client of the identity provider.
app-dev: app/node_modules/.package-lock.json
	cd app && npm run dev

# Checks the app's formatting, lints it and checks its types. The app is not
# a part of make lint and make test: it uses only the API, and nothing else
# in the repository depends on it.
app-lint: app/node_modules/.package-lock.json
	cd app && npm run lint

# Runs the app's tests, on the example installation.
app-test: app/node_modules/.package-lock.json
	cd app && npm test

# Tests the server of the app's image: nginx with the image's configuration,
# in front of an API that the tests serve, and alone.
app-test-server: TESTS ?= ./test/app/...
app-test-server:
	mkdir -p .out/app/assets
	echo '<!doctype html><title>the app</title>' > .out/app/index.html
	printf '%4096s' '' > .out/app/assets/app.js
	$(APP_SERVERS) up --detach --force-recreate
	$(call GO,$(AMONG_APP_SERVERS)) $(GO_TEST) $(TESTS); \
		status=$$?; [ $$status = 0 ] || $(APP_SERVERS) logs --no-color --tail 40; \
		$(APP_SERVERS) down --volumes; exit $$status

# Builds the app and installs it in the local cluster at
# http://localhost:8082, after make deploy. Its server passes the requests
# under /v1 and /a2a on to the API, with the master key. The image ID
# annotation restarts the pod when the image changes.
app: app-image
	kind load docker-image --name $(CLUSTER) $(APP_IMAGE)
	$(KUBECTL) apply --server-side --force-conflicts --filename deploy/app.yaml
	$(KUBECTL) apply --server-side --force-conflicts --field-manager make-app --filename hack/kind/app.yaml
	image=$$(docker image inspect --format '{{.Id}}' $(APP_IMAGE)) && \
	$(KUBECTL) --namespace aviary-system patch deployment aviary-app --type merge \
		--patch '{"spec": {"template": {"metadata": {"annotations": {"aviary-project.dev/image-id": "'$$image'"}}}}}'
	$(KUBECTL) --namespace aviary-system rollout status deployment/aviary-app --timeout 120s
	@echo "The app is at http://localhost:8082"

# Builds only its image.
app-image:
	$(call BAKE) app

# Packages the chart, with Substrate, as .out/dist/aviary-<version>.tgz. CHART_IMAGES names a
# file with Aviary's own images, such as that of make release, whose chart is installed
# without naming them. It does not run them all.
CHART_IMAGES ?=
chart: $(CHART_SUBSTRATE)
	rm -rf .out/package && mkdir -p .out/package $(DIST)
	cp -R $(CHART) .out/package
	cp LICENSE NOTICE .out/package/aviary
	$(if $(CHART_IMAGES),grep -vE '^(#|aviary-(app|harness-base|sources):)' $(CHART_IMAGES) >> .out/package/aviary/files/images.yaml)
	helm package .out/package/aviary --destination $(DIST) $(if $(filter v%,$(VERSION)),--version $(VERSION:v%=%) --app-version $(VERSION))

# Makes the local cluster, unless it exists. The nodes answer ARP for the
# addresses they route, which gVisor needs on kind, pull the images of a
# mirrored registry from its mirror, and run a registry for the harness and
# runner images.
cluster-up:
ifneq ($(KEPT),)
	mkdir -p '$(KEPT)/volumes' .out
	$(KEPT_MOUNTS) $(KIND_CONFIG) > .out/$(CLUSTER)-cluster.yaml
endif
	kind get clusters 2>/dev/null | grep -qx $(CLUSTER) || \
		kind create cluster --name $(CLUSTER) --image $(NODE_IMAGE) --config $(if $(KEPT),.out/$(CLUSTER)-cluster.yaml,$(KIND_CONFIG))
ifneq ($(KEPT),)
# kind cannot add a mount to a cluster that was made without DATA.
	docker inspect --format '{{range .Mounts}}{{println .Type .Destination}}{{end}}' $(CLUSTER)-control-plane | \
		grep -qx 'bind /var/local-path-provisioner' || \
		{ echo "The cluster $(CLUSTER) keeps no data, as it was made without DATA: make cluster-down deletes it." >&2; exit 1; }
	$(KUBECTL) replace --force --filename hack/kind/storage-class.yaml
endif
	for node in $$(kind get nodes --name $(CLUSTER)); do \
		docker exec $$node sysctl -q -w net.ipv4.conf.all.proxy_arp=1 || exit 1; \
	done
	for mirror in $(NODE_MIRRORS); do \
		registry=$${mirror%%=*}; mirror=$${mirror#*=}; \
		case $$mirror in */*) root=$${mirror%%/*}/v2/$${mirror#*/};; *) root=$$mirror/v2;; esac; \
		for node in $$(kind get nodes --name $(CLUSTER)); do \
			docker exec $$node mkdir -p /etc/containerd/certs.d/$$registry && \
			printf '[host."https://%s"]\n  capabilities = ["pull", "resolve"]\n  override_path = true\n' $$root | \
				docker exec --interactive $$node tee /etc/containerd/certs.d/$$registry/hosts.toml > /dev/null || exit 1; \
		done; \
	done
	$(KUBECTL) apply --filename hack/kind/registry.yaml
	$(KUBECTL) --namespace registry rollout status deployment/registry --timeout 300s

# Stops the nodes of the local cluster and keeps their data, until make
# cluster-start.
cluster-stop:
	docker stop $$(kind get nodes --name $(CLUSTER))

# Starts the stopped nodes again. They lose the ARP setting of cluster-up when
# they stop.
cluster-start:
	docker start $$(kind get nodes --name $(CLUSTER))
	for node in $$(kind get nodes --name $(CLUSTER)); do \
		docker exec $$node sysctl -q -w net.ipv4.conf.all.proxy_arp=1 || exit 1; \
	done
	for try in $$(seq 60); do \
		$(KUBECTL) get --raw /readyz > /dev/null 2>&1 && break; sleep 2; \
	done
	$(KUBECTL) wait --for condition=Ready nodes --all --timeout 120s

cluster-down:
	kind delete cluster --name $(CLUSTER)

build: build-supervisor build-runner build-mock-llm $(HARNESS_BUILDS)

build-supervisor: $(SUBSTRATE_OUT)/source/go.mod
	$(call BAKE) supervisor

build-runner:
	$(call BAKE) runner

build-mock-llm:
	$(call BAKE) mock-llm

build-harness-base:
	$(call BAKE) harness-base

$(HARNESS_BUILDS): build-harness-%: build-harness-base
	$(call BAKE) harness-$*

# Loads the images into the cluster's nodes, and pushes the harness and
# runner images from a node into the cluster's registry, where Substrate
# pulls them by digest as localhost:5001. HARNESS_VALUES names them for the
# chart.
define LOAD_IMAGES
kind load docker-image --name $(CLUSTER) $(SUPERVISOR_IMAGE) $(MOCK_LLM_IMAGE)
kind load docker-image --name $(CLUSTER) --nodes $(CLUSTER)-control-plane $(HARNESS_IMAGES) $(RUNNER_IMAGE)
mkdir -p .out
registry=$$($(KUBECTL) --namespace registry get service registry --output jsonpath='{.spec.clusterIP}'):5000 && \
ctr="docker exec $(CLUSTER)-control-plane ctr --namespace k8s.io" && \
printf 'sandbox:\n  builtins:\n$(if $(filter codex,$(HARNESSES)),,    codex: null\n)' > $(HARNESS_VALUES).new && \
for image in $(HARNESS_IMAGES) $(RUNNER_IMAGE); do \
	$$ctr images tag --force docker.io/library/$$image $$registry/$$image > /dev/null && \
	$$ctr images push --plain-http $$registry/$$image > /dev/null && \
	digest=$$($$ctr images ls name==$$registry/$$image | awk 'NR == 2 { print $$3 }') && \
	[ -n "$$digest" ] && \
	name=$${image%:dev} && \
	case $$name in \
		aviary-harness-*) printf '    %s:\n      image: localhost:5001/%s@%s\n' $${name#aviary-harness-} $$name $$digest ;; \
		*) printf 'runner:\n  image: localhost:5001/%s@%s\n' $$name $$digest ;; \
	esac >> $(HARNESS_VALUES).new || exit 1; \
done
mv $(HARNESS_VALUES).new $(HARNESS_VALUES)
endef

images:
	$(BUILD_IMAGES) build
	$(LOAD_IMAGES)

# Makes all of a release of VERSION, such as v0.1.0, from the commit that is checked out: its
# images, for amd64 and arm64, which it pushes to REGISTRY, such as ghcr.io/aviary-project,
# the chart and the manifest of the app, which install them, and the archives of the CLI.
# .out/dist has the files, and in images.yaml the addresses of the images, which have no tag
# yet. If anything fails, there is no images.yaml. Docker's own builder cannot do this. docker
# buildx create --use makes one that can, and needs to run programs for the architecture that
# this machine is not of.
release: $(CHART_SUBSTRATE)
	@[ -n "$(REGISTRY)" ] || { echo "Name the registry, with a path if the images are under one: REGISTRY=registry.example.com/aviary" >&2; exit 1; }
	rm -rf $(DIST) && mkdir -p $(DIST)
	$(MAKE) cli-archives
	REVISION=$$(git describe --always --abbrev=40 --exclude '*' --dirty) CREATED=$$(git log -1 --format=%cI) \
		$(call BAKE,$(REGISTRY)) --metadata-file .out/release.json release
	jq --raw-output '.[] | select(."containerimage.digest"?) | (."image.name" | sub(".*/"; "")) + ": " + ."image.name" + ":$(VERSION)@" + ."containerimage.digest"' \
		.out/release.json > .out/release.yaml
	$(MAKE) chart CHART_IMAGES=.out/release.yaml
	image=$$(sed -n 's/^aviary-app: //p' .out/release.yaml) && [ -n "$$image" ] && \
		sed "s|image: $(APP_IMAGE)|image: $$image|" deploy/app.yaml > $(DIST)/aviary-app.yaml
	$(call IN_GO) sh -c 'cd $(DIST) && sha256sum aviary-app.yaml >> aviary_checksums.txt'
	mv .out/release.yaml $(DIST)/images.yaml

# With DATA, the encryption key is kept there, with the database whose secrets it
# encrypts. The Secret is made of it, unless the cluster has it, before the chart makes
# one with another key.
ENCRYPTION_KEY = { [ -s '$(KEPT)/encryption.key' ] || openssl rand -base64 32 > '$(KEPT)/encryption.key'; } && cat '$(KEPT)/encryption.key'
ENCRYPTION = $(if $(KEPT),$(KUBECTL) --namespace aviary-system get secret aviary-encryption > /dev/null 2>&1 || \
	$(KUBECTL) --namespace aviary-system create secret generic aviary-encryption --from-literal=k1="$$($(ENCRYPTION_KEY))")

# Installs the chart, or PACKAGE.
INSTALL = $(HELM) upgrade --install aviary $(or $(PACKAGE),$(CHART)) --namespace aviary-system --wait --timeout 10m $(if $(PACKAGE),,$(BUILT_SUPERVISOR))
# The image ID annotation restarts the pods that run the Supervisor image when the image
# changes.
BUILT_SUPERVISOR = --set supervisor.image=$(SUPERVISOR_IMAGE) $(foreach pods,supervisor stateMetrics, \
	--set-string '$(pods).podAnnotations.aviary-project\.dev/image-id='$$(docker image inspect --format '{{.Id}}' $(SUPERVISOR_IMAGE)))

# Creates the space default with the installation's master key, unless only Space
# resources make spaces. curl reads the key from its input, so that no command line
# has it. The node port takes a moment to answer.
CREATE_SPACE = status=$$($(KUBECTL) --namespace aviary-system get secret aviary-master-key --output json | \
		jq -r '"Authorization: Bearer " + (.data.key | @base64d)' | \
		docker exec --interactive $(CLUSTER)-control-plane curl --header @- --silent --show-error --connect-timeout 2 --retry 30 --retry-delay 1 --retry-connrefused \
		--output /dev/null --write-out '%{http_code}' --request PUT http://$(CLUSTER)-control-plane:30080/v1/spaces/default) && \
	case $$status in \
		200 | 201) ;; \
		409) echo "Declare the space default to use it: status $$status" ;; \
		*) echo "The space default was not created: status $$status" >&2; exit 1 ;; \
	esac

# Installs Aviary with Agent Substrate, after make images, creates the space
# default, and runs make gvisor. The sandboxes' localhost is the address that
# Docker gives containers for their host, so a model provider at localhost
# reaches a model server on this machine. VALUES adds values files, for example
# make deploy VALUES=my-values.yaml
deploy: $(CHART_SUBSTRATE)
	$(KUBECTL) create namespace aviary-system --dry-run=client --output yaml | $(KUBECTL) apply -f -
	$(ENCRYPTION)
	host=$$(docker run --rm --add-host host:host-gateway --entrypoint getent $(NODE_IMAGE) ahostsv4 host | head -n 1 | cut -d ' ' -f 1) && \
	[ -n "$$host" ] && \
	$(INSTALL) --set egress.localhost=$$host --values hack/kind/values.yaml $(addprefix --values ,$(wildcard $(HARNESS_VALUES)) $(VALUES))
	$(KUBECTL) apply --filename hack/kind/api.yaml
	$(CREATE_SPACE)
	$(MAKE) gvisor
	@echo "The API is at http://localhost:8080. It takes the master key that this prints:"
	@echo "  $(KUBECTL) --namespace aviary-system get secret aviary-master-key --output jsonpath='{.data.key}' | base64 --decode"

# Applies a file with the resources that declare a space, for example
# make space FILE=hack/kind/example-space.yaml
# With PRUNE=1, it also deletes what was applied to the space before and is not in the
# file, an agent with its sessions. kubectl gets the kinds that a space holds, since by
# itself it prunes others: namespaces, for one.
SPACE_HOLDS := Member SecretStore ModelProvider MCPServer Sandbox Agent
space:
	@[ -n "$(FILE)" ] || { echo "Name the file: make space FILE=hack/kind/example-space.yaml" >&2; exit 1; }
	$(KUBECTL) apply --filename $(FILE) $(if $(filter 1,$(PRUNE)),--prune --all $(SPACE_HOLDS:%=--prune-allowlist=aviary-project.dev/v1alpha1/%))

# Copies the gVisor releases that the cluster's SandboxConfig enables and locates in
# the chart's store, for the nodes' architectures, from the same paths under
# STORAGE_GOOGLEAPIS_COM. atelet downloads them from the store, and tries
# again after a failed download. Each release is downloaded once into
# .out/gvisor and verified against its sha256. The upload runs on a store
# pod's node: the store's network policy admits only Substrate, but a node
# always reaches its own pods.
gvisor:
	mkdir -p .out/gvisor
	config=$$($(KUBECTL) get sandboxconfig gvisor-default --output json) && \
	archs=$$($(KUBECTL) get nodes --output json | jq -c '[.items[].status.nodeInfo.architecture] | unique') && \
	releases=$$(printf '%s\n' "$$config" | \
		jq -r --argjson archs "$$archs" '.spec.versions[] | select(.state == "Enabled") | .assets | to_entries[] | select(.key | IN($$archs[])) | .value.gvisor | select(.url | startswith("s3://aviary/")) | .url + "@" + .sha256') || exit 1; \
	[ -n "$$releases" ] || exit 0; \
	store=$$($(KUBECTL) --namespace aviary-system get pods --selector app.kubernetes.io/component=store \
		--field-selector status.phase=Running --output jsonpath='{.items[0].spec.nodeName} {.items[0].status.podIP}') && \
	[ -n "$$store" ] || { echo "The cluster has no store of the chart to copy the releases of gVisor into." >&2; exit 1; }; \
	node=$${store% *} && ip=$${store#* } && \
	user=$$($(KUBECTL) --namespace aviary-system get secret aviary-store --output json | \
		jq -r '(.data.accessKeyId | @base64d) + ":" + (.data.secretAccessKey | @base64d)') && \
	for release in $$releases; do \
		url=$${release%@*} && sum=$${release##*@} && name=$${url#s3://aviary/} && \
		file=.out/gvisor/$$sum; \
		if [ ! -e $$file ]; then \
			curl --fail --silent --show-error --location --output $$file.$$$$ $(STORAGE_GOOGLEAPIS_COM)/$$name || \
				{ rm -f $$file.$$$$; exit 1; }; \
			openssl dgst -sha256 -r $$file.$$$$ | grep -q "^$$sum " || \
				{ rm -f $$file.$$$$; echo "The checksum of $(STORAGE_GOOGLEAPIS_COM)/$$name is not $$sum." >&2; exit 1; }; \
			mv $$file.$$$$ $$file; \
		fi; \
		docker exec --interactive $$node sh -c 'cat > /tmp/gvisor.tar.zstd' < $$file && \
		docker exec $$node curl --fail --silent --show-error --aws-sigv4 aws:amz:us-east-1:s3 --user "$$user" \
			--upload-file /tmp/gvisor.tar.zstd http://$$ip:7070/aviary/$$name && \
		docker exec $$node rm /tmp/gvisor.tar.zstd || exit 1; \
	done

START_KEYCLOAK = $(KUBECTL) apply -f hack/kind/keycloak.yaml
ENABLE_SIGN_IN = $(KUBECTL) --namespace localhost rollout status deployment/keycloak --timeout 300s && \
	$(KUBECTL) apply -f hack/kind/keycloak-space.yaml && \
	$(HELM) upgrade aviary $(or $(PACKAGE),$(CHART)) --namespace aviary-system --reuse-values \
		--values hack/kind/keycloak-values.yaml --wait --timeout 10m

# Installs Keycloak, with the realm of hack/kind/keycloak.yaml, at
# http://keycloak.localhost:8081, and has the callers of the installed Aviary
# sign in with its tokens, as hack/kind/keycloak-values.yaml says, with the
# roles of hack/kind/keycloak-space.yaml in the space default. make deploy
# installs Aviary without sign-in again: run make keycloak after it.
keycloak: $(CHART_SUBSTRATE)
	$(START_KEYCLOAK)
	$(ENABLE_SIGN_IN)
	@echo "Keycloak is at http://keycloak.localhost:8081"

# Installs OpenBao in dev mode, a secret store for the spaces, at
# http://openbao.openbao.svc.cluster.local:8200 in the cluster. It keeps its
# data in memory, and its root token is in the Secret openbao-root of the
# namespace openbao.
openbao:
	$(KUBECTL) create namespace openbao --dry-run=client --output yaml | $(KUBECTL) apply -f -
	$(KUBECTL) --namespace openbao get secret openbao-root > /dev/null 2>&1 || \
		$(KUBECTL) --namespace openbao create secret generic openbao-root --from-literal=token="$$(openssl rand -hex 24)"
	$(KUBECTL) apply -f hack/kind/openbao.yaml
	$(KUBECTL) --namespace openbao rollout status deployment/openbao --timeout 180s
	@echo "OpenBao is at http://openbao.openbao.svc.cluster.local:8200 in the cluster"

# Installs Headlamp, a web UI for the cluster's resources, logs and events,
# at http://localhost:4466.
headlamp:
	$(KUBECTL) apply -f hack/kind/headlamp.yaml
	$(KUBECTL) --namespace headlamp rollout status deployment/headlamp --timeout 300s
	@echo "Headlamp is at http://localhost:4466"

# Installs Prometheus for the metrics of Aviary and Agent Substrate, Loki and
# Alloy for the logs of the pods in aviary-system, ate-system and
# aviary-runtime, and Grafana with the dashboards in deploy/grafana at
# http://localhost:3000. Each reads its configuration only when it starts, so
# Grafana is restarted, and the others, whose data lasts only as long as their
# pods, are restarted when their ConfigMap changes.
grafana:
	$(KUBECTL) create namespace monitoring --dry-run=client --output yaml | $(KUBECTL) apply -f -
	$(KUBECTL) create configmap grafana-dashboards --namespace monitoring \
		--from-file deploy/grafana/aviary.json --from-file deploy/grafana/substrate.json --dry-run=client --output yaml | \
		$(KUBECTL) apply --server-side -f -
	$(KUBECTL) apply -f hack/kind/prometheus.yaml -f hack/kind/loki.yaml -f hack/kind/alloy.yaml -f hack/kind/grafana.yaml
	for app in prometheus loki alloy; do \
		version=$$($(KUBECTL) --namespace monitoring get configmap $$app --output jsonpath='{.metadata.resourceVersion}') && \
		$(KUBECTL) --namespace monitoring patch deployment $$app --type merge \
			--patch '{"spec": {"template": {"metadata": {"annotations": {"aviary-project.dev/config-version": "'$$version'"}}}}}' || exit 1; \
	done
	$(KUBECTL) --namespace monitoring rollout restart deployment/grafana
	for app in prometheus loki alloy grafana; do \
		$(KUBECTL) --namespace monitoring rollout status deployment/$$app --timeout 300s || exit 1; \
	done
	@echo "Grafana is at http://localhost:3000"

# The harnesses that the e2e tests. The first also runs the tests that do not
# depend on a harness.
E2E_HARNESSES ?= $(HARNESSES)

# Run the e2e in a new cluster, first without sign-in and then as e2e-signin
# has it. Each run tests what fits the installation and skips the rest.
# The cluster is deleted if the tests pass.
# After a failure it is kept, with its logs and kubeconfig in
# .out/e2e/<cluster>:
# KUBECONFIG=.out/e2e/aviary-e2e/host.kubeconfig kubectl get pods --all-namespaces
# make e2e-up e2e-run installs a change there and runs the tests again, and
# make e2e-down deletes the cluster. PACKAGE tests a release in place of this checkout.
e2e:
	$(MAKE) e2e-down
	$(MAKE) e2e-up || { $(MAKE) e2e-logs; exit 1; }
	# Bring up the issuer while the first run still uses anonymous access.
	$(START_KEYCLOAK)
	$(MAKE) e2e-run
	$(MAKE) e2e-signin
	$(MAKE) e2e-down

# The migrations, as a number.
SCHEMA = $$(cat supervisor/internal/store/migrations/*.sql | cksum | cut -d ' ' -f 1)

# Installs Aviary for the e2e, without sign-in and with the mock model server
# and OpenBao, in its cluster, which is made unless it exists. The database of
# a cluster that exists has run its migrations: once they have changed, only a
# new cluster will do.
e2e-up: $(CHART_SUBSTRATE)
	# Docker would make the folders that the nodes mount as root's.
	mkdir -p $(E2E_OUT) .out/e2e/folders
	# With BUILD_JOBS, the cluster is made and the tests are compiled beside the images.
	$(BUILD_IMAGES) cluster-up $(if $(PACKAGE),build-mock-llm,build) e2e-build CLUSTER=$(CLUSTER) KIND_CONFIG=$(KIND_CONFIG) DATA=
	$(KUBECTL) create namespace aviary-system --dry-run=client --output yaml | $(KUBECTL) apply -f -
	schema=$(SCHEMA) && \
	had=$$($(KUBECTL) get namespace aviary-system --output jsonpath='{.metadata.annotations.aviary-project\.dev/schema}') && \
	if [ "$${had:-$$schema}" != "$$schema" ]; then \
		echo "The migrations have changed since the cluster $(CLUSTER) was made: run make e2e-down first." >&2; exit 1; \
	fi && \
	$(KUBECTL) annotate --overwrite namespace aviary-system aviary-project.dev/schema=$$schema
	$(if $(PACKAGE),kind load docker-image --name $(CLUSTER) $(MOCK_LLM_IMAGE),$(LOAD_IMAGES))
	$(KUBECTL) apply --filename test/e2e/mock-llm.yaml
	$(KUBECTL) --namespace aviary-e2e rollout restart deployment/mock-llm
	$(MAKE) openbao CLUSTER=$(CLUSTER)
	$(KUBECTL) apply --filename hack/kind/api.yaml
	$(INSTALL) --values test/e2e/values.yaml $(if $(PACKAGE),,--values $(HARNESS_VALUES))
	$(CREATE_SPACE)
	$(MAKE) gvisor CLUSTER=$(CLUSTER) DATA=
	$(KUBECTL) --namespace aviary-e2e rollout status deployment/mock-llm --timeout 120s

# Compiles the tests, which e2e-run then finds in Go's cache.
e2e-build:
	$(call GO) test -c -o /dev/null ./test/e2e

# Run the tests in the cluster from e2e-up: e2e-run those of everyday use, and
# e2e-reliability those that put it under load, break something on purpose or
# wait for long.
# The tests run on the kind network and reach the API at the node port that
# hack/kind/api.yaml opens, as a client would, and Keycloak at its own.
e2e-run: E2E_TESTS := -skip '^TestReliability$$'
e2e-reliability: E2E_TESTS := -run '^TestReliability$$'
e2e-run e2e-reliability:
	mkdir -p $(E2E_OUT)
	kind get kubeconfig --internal --name $(CLUSTER) > $(E2E_OUT)/kubeconfig
	$(call GO,--network kind --env AVIARY_E2E_KUBECONFIG=/src/$(E2E_OUT)/kubeconfig \
		--env AVIARY_E2E_API=http://$(CLUSTER)-control-plane:30080 \
		--env AVIARY_E2E_KEYCLOAK=http://$(CLUSTER)-control-plane:30081 \
		--env AVIARY_E2E_HARNESSES="$(E2E_HARNESSES)") test -count=1 -timeout 30m -v ./test/e2e/... $(E2E_TESTS) $(TESTS); \
		status=$$?; [ $$status = 0 ] || $(MAKE) e2e-logs; exit $$status

# Writes the log of each of the installation's pods to $(E2E_OUT), and how the pods and the
# events are, for as much as was installed.
e2e-logs:
	mkdir -p $(E2E_OUT)
	-$(KUBECTL) get pods,jobs,workerpools.ate.dev --all-namespaces --output wide > $(E2E_OUT)/pods.txt 2>&1
	-$(KUBECTL) get events --all-namespaces --sort-by .lastTimestamp > $(E2E_OUT)/events.txt 2>&1
	-for namespace in aviary-system aviary-runtime ate-system podcertificate-controller-system aviary-e2e; do \
		for pod in $$($(KUBECTL) --namespace $$namespace get pods --output name); do \
			$(KUBECTL) --namespace $$namespace logs $$pod --all-containers --prefix --tail -1 > $(E2E_OUT)/$${pod#pod/}.log 2>&1; \
		done; \
	done
	@echo "e2e failed: the cluster $(CLUSTER) is kept, and its logs are in $(E2E_OUT)"

# Has the callers of the installation from e2e-up sign in, and its sessions
# work in folders and reach the ports of a computer as those of the desktop
# app do, until the next e2e-up, and runs the tests of that.
e2e-signin: $(CHART_SUBSTRATE)
	$(START_KEYCLOAK)
	$(KUBECTL) apply --filename test/e2e/folders.yaml
	{ $(KUBECTL) --namespace aviary-e2e rollout status daemonset/folders --timeout 60s && \
		$(ENABLE_SIGN_IN) --set sandbox.folders=true --set egress.computerPort=15443; } || { $(MAKE) e2e-logs; exit 1; }
	$(MAKE) e2e-run

# Installs PACKAGE as people do who follow the documentation, without any value and in a new
# cluster that kind makes by itself. It has a conversation there with the command of the same
# release and opens its app, which are beside the package. After a failure, it keeps what
# make e2e keeps.
e2e-install: build-mock-llm
	$(MAKE) e2e-down
	mkdir -p $(E2E_OUT)
	kind create cluster --name $(CLUSTER) --wait 2m
	kind load docker-image --name $(CLUSTER) $(MOCK_LLM_IMAGE)
	$(KUBECTL) apply --filename test/e2e/mock-llm.yaml
	bash test/e2e/install.sh $(PACKAGE) $(addprefix $(dir $(PACKAGE)),aviary_$(HOST_OS)_$(HOST_ARCH).tar.gz aviary-app.yaml) || { $(MAKE) e2e-logs; exit 1; }
	$(MAKE) e2e-down

# Run the control client in the isolated two-worker cluster from e2e-up.
e2e-restore:
	mkdir -p $(E2E_OUT)/restore
	$(call GO,--env CGO_ENABLED=0) test -c -o $(E2E_OUT)/restore/sandbox.test ./supervisor/internal/sandbox
	bash test/turn-control/restore.sh $(CLUSTER) $(E2E_OUT)/restore "$(firstword $(E2E_HARNESSES))"

e2e-down: cluster-down
	rm -f $(E2E_KUBECONFIG) $(E2E_OUT)/kubeconfig

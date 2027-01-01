# The images of Aviary, and how each is built. For development, make builds them into Docker,
# as aviary-<name>:dev. make release builds those of a release in one build, for each platform,
# and pushes them: what one is made from is what the others of that build are, and if one
# fails, there is no release.

# Where a release goes, such as ghcr.io/aviary-project. Empty: into Docker.
variable "REGISTRY" {
  default = ""
}
variable "PLATFORMS" {
  default = "linux/amd64,linux/arm64"
}
# The version of the release, such as v0.1.0, and its commit with the time of that.
variable "VERSION" {
  default = "dev"
}
variable "REVISION" {
  default = ""
}
variable "CREATED" {
  default = ""
}
# The harnesses to build. Those besides codex are the examples, which no release has.
variable "HARNESSES" {
  default = "codex opencode claude-code"
}
# The source of the Agent Substrate release that the chart installs, which make downloads.
variable "SUBSTRATE_DIR" {
  default = ""
}

# Where the CI keeps the layers of the runner, which takes the longest to build. Empty: nowhere.
variable "RUNNER_CACHE" {
  default = ""
}

# Mirrors of the public registries and of the packages. See docs/src/content/docs/contribute/development.md.
variable "DOCKER_IO" {
  default = "docker.io"
}
variable "GCR_IO" {
  default = "gcr.io"
}
variable "GHCR_IO" {
  default = "ghcr.io"
}
variable "GOPROXY" {
  default = null
}
variable "NPM_CONFIG_REGISTRY" {
  default = null
}
variable "CRATES_IO" {
  default = null
}
variable "DEB_DEBIAN_ORG" {
  default = null
}
variable "DL_CDN_ALPINELINUX_ORG" {
  default = null
}

function "description" {
  params = [image]
  result = lookup({
    supervisor    = "The API of Aviary, which registers agents and runs their turns in sandboxes on Kubernetes."
    runner        = "What runs an agent's harness in its sandbox for Aviary."
    app           = "The web app of Aviary, in which people set up agents and talk to them."
    harness-base  = "What the harness images of Aviary are built from: Node.js, Python with uv, Git, ripgrep and jq."
    harness-codex = "The Codex CLI with its ACP adapter, for the sandboxes of Aviary. Not affiliated with OpenAI."
    sources       = "The source code of the packages of Debian and Alpine in the images of the same release of Aviary, which are under the GPL and other licenses."
  }, image, "")
}
# The standard labels, all of them, since an image has those of its base otherwise, and where the
# sources of what is in the images are.
function "labels" {
  params = [image]
  result = REGISTRY == "" ? {} : merge({
    "org.opencontainers.image.title"       = "aviary-${image}"
    "org.opencontainers.image.description" = description(image)
    "org.opencontainers.image.url"         = "https://github.com/aviary-project/aviary"
    "org.opencontainers.image.source"      = "https://github.com/aviary-project/aviary"
    "org.opencontainers.image.version"     = VERSION
    "org.opencontainers.image.revision"    = REVISION
    "org.opencontainers.image.created"     = CREATED
    "dev.aviary-project.sources"           = "${REGISTRY}/aviary-sources:${VERSION}"
  }, image == "sources" ? {} : { "org.opencontainers.image.licenses" = "Apache-2.0" })
}

# What the images have in common: _<name> has it for each.
target "image" {
  matrix = {
    image = concat(["supervisor", "runner", "app", "mock-llm", "sources", "harness-base"], formatlist("harness-%s", split(" ", HARNESSES)))
  }
  name    = "_${image}"
  context = "."
  # The repository, from which an image takes the licenses that go with it.
  contexts = {
    project = "."
  }
  args = {
    DOCKER_IO              = DOCKER_IO
    GCR_IO                 = GCR_IO
    GHCR_IO                = GHCR_IO
    GOPROXY                = GOPROXY
    NPM_CONFIG_REGISTRY    = NPM_CONFIG_REGISTRY
    CRATES_IO              = CRATES_IO
    DEB_DEBIAN_ORG         = DEB_DEBIAN_ORG
    DL_CDN_ALPINELINUX_ORG = DL_CDN_ALPINELINUX_ORG
    VERSION                = VERSION
  }
  tags      = REGISTRY == "" ? ["aviary-${image}:dev"] : []
  platforms = REGISTRY == "" ? [] : split(",", PLATFORMS)
  # By its digest alone: nothing has a tag before it is tested.
  output = [REGISTRY == "" ? "type=docker" : "type=image,name=${REGISTRY}/aviary-${image},push-by-digest=true,name-canonical=true,push=true"]
  labels = labels(image)
  # A registry shows these of an image for several platforms, and not its labels.
  annotations = [for name, value in labels(image) : "index:${name}=${value}"]
  # Docker adds the time of the build to an image otherwise. The base would be another one each
  # time, on which every harness is installed again.
  attest = REGISTRY == "" ? ["type=provenance,disabled=true"] : [
    "type=provenance,mode=max",
    "type=sbom,generator=${DOCKER_IO}/docker/buildkit-syft-scanner:1.13.0@sha256:a190379321cf51fba8c284a1834555b55e7bf58d577d574db23370461defc430",
  ]
}

group "release" {
  targets = ["supervisor", "runner", "app", "harness-base", "harness-codex", "sources"]
}

target "supervisor" {
  inherits   = ["_supervisor"]
  dockerfile = "images/supervisor/Dockerfile"
  contexts = {
    substrate = SUBSTRATE_DIR
  }
}

target "runner" {
  inherits   = ["_runner"]
  context    = "runner"
  dockerfile = "../images/runner/Dockerfile"
  cache-from = RUNNER_CACHE == "" ? [] : ["type=local,src=${RUNNER_CACHE}"]
  cache-to   = RUNNER_CACHE == "" ? [] : ["type=local,dest=${RUNNER_CACHE}"]
}

target "app" {
  inherits   = ["_app"]
  dockerfile = "images/app/Dockerfile"
}

target "harness-base" {
  inherits = ["_harness-base"]
  context  = "images/harness-base"
}

target "harness" {
  matrix = {
    harness = split(" ", HARNESSES)
  }
  name     = "harness-${harness}"
  inherits = ["_harness-${harness}"]
  context  = harness == "codex" ? "images/harness-codex" : "examples/${harness}"
  contexts = {
    "aviary-harness-base:dev" = "target:harness-base"
  }
}

# The sources of the packages in the other images of a release.
target "sources" {
  inherits = ["_sources"]
  context  = "images/sources"
  contexts = {
    "aviary-supervisor:dev"    = "target:supervisor"
    "aviary-runner:dev"        = "target:runner"
    "aviary-app:dev"           = "target:app"
    "aviary-harness-codex:dev" = "target:harness-codex"
  }
}

# The model server of the tests, which no release has.
target "mock-llm" {
  inherits   = ["_mock-llm"]
  dockerfile = "images/mock-llm/Dockerfile"
}

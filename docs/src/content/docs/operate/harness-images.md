---
title: Harness images
description: Run agents with OpenCode, Claude Code or your own harness, by building an image for it.
---

The image of a sandbox contains its harness, the program that runs the agent.
Aviary comes with an image for Codex. To use another harness, build an image, push
it to your registry and [make it available](#use-the-image) to spaces.

## OpenCode

OpenCode needs a model provider that serves the Chat Completions API. Build its
image from the example in the Aviary repository, at the version that you run:

```bash
docker buildx build --push --tag registry.example.com/opencode:1 \
  --build-context aviary-harness-base:dev=docker-image://ghcr.io/aviary-project/aviary-harness-base:v<version> \
  https://github.com/aviary-project/aviary.git#v<version>:examples/opencode
```

The build prints the digest of the image, which you need to
[use it](#use-the-image). If your nodes have another architecture than your
machine, name theirs, such as `--platform linux/amd64`.

## Claude Code

Claude Code is not open source, so Aviary publishes no image with it. Build one
for your organization from `examples/claude-code`, as you would
[OpenCode's](#opencode).

[Anthropic's terms](https://code.claude.com/docs/en/legal-and-compliance)
apply to the image and its use. Keep it in a registry of your organization,
and read their conditions before you offer Claude Code to anyone outside it.

Its agents need a model provider that serves Anthropic's Messages API.

## Build an image

An image has to meet the [harness contract](../reference/harness.md). Aviary's base
image already meets a part of it. It contains Node.js, npm, Python, pip, uv, Git,
`jq`, ripgrep, and the user `agent` with the UID 10000.

1. Write a script that gives the harness the model of the agent, such as
   `my-harness-aviary`:

   ```sh
   #!/bin/sh
   # Pass on the headers in AVIARY_LLM_HEADERS too, a JSON object.
   export MY_HARNESS_URL="$AVIARY_LLM_BASE_URL"
   export MY_HARNESS_KEY="$AVIARY_LLM_API_KEY"
   export MY_HARNESS_MODEL="$AVIARY_LLM_MODEL"
   exec my-harness-acp
   ```

2. Write a `Dockerfile` that installs the harness, with an adapter for the
   [Agent Client Protocol](https://agentclientprotocol.com) if it needs one:

   ```dockerfile
   FROM ghcr.io/aviary-project/aviary-harness-base:v<version>
   USER root
   RUN npm install --global my-harness-acp
   COPY --chmod=755 my-harness-aviary /usr/local/bin/my-harness-aviary
   ENV AVIARY_HARNESS_COMMAND=my-harness-aviary \
       AVIARY_INSTRUCTIONS_FILE=/home/.my-harness/AGENTS.md
   USER 10000:10000
   ```

3. Test the image without a cluster. Put both files in `examples/my-harness` of a
   checkout of Aviary, with [what the runner needs](../contribute/development.md#what-you-need):

   ```bash
   make test-harness HARNESSES=my-harness
   ```

   The tests use a mock model server with the Chat Completions, Responses and
   Messages APIs.

4. Build the image, and push it to your registry:

   ```bash
   docker buildx build --push --tag registry.example.com/my-harness:1 examples/my-harness
   ```

Complete examples are in the repository:
[Codex](https://github.com/aviary-project/aviary/tree/main/images/harness-codex),
[OpenCode](https://github.com/aviary-project/aviary/tree/main/examples/opencode) and
[Claude Code](https://github.com/aviary-project/aviary/tree/main/examples/claude-code).

## Use the image

To use the image in one space, define a [sandbox](../use/agents.md#choose-a-sandbox)
with its digest:

```bash
aviary sandboxes create opencode --cpu 2 --memory 2Gi \
  --image registry.example.com/opencode@sha256:…
```

To use it in all spaces, add it to the built-in sandboxes in the
[chart's values](../reference/configuration.md#sandboxes):

```yaml
sandbox:
  builtins:
    opencode:
      image: registry.example.com/opencode@sha256:…
```

Agents select it with `--sandbox opencode`. If your registry needs credentials, set up
[access for the sandboxes](./installation.md#private-registries).

If turns fail with the image, read the
[errors of the harness](./troubleshooting.md#harness_error).

To update the harness, change the digest. Sessions usually get the new image the
[next time they wake](./upgrades.md#sandboxes-after-an-upgrade). Keep the same harness
and the same UID in it, or the turns of existing sessions fail.

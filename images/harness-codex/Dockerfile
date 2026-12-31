FROM aviary-harness-base:dev
USER root
ARG NPM_CONFIG_REGISTRY
COPY package.json package-lock.json .npmrc /usr/local/lib/harness/
# Codex comes with the libraries of its voice mode and with a bubblewrap for its own
# sandbox, and uses neither here.
RUN --mount=type=cache,target=/root/.npm \
    cd /usr/local/lib/harness && npm ci && \
    rm -r node_modules/@openai/codex-linux-*/vendor/*/codex-resources/voice \
        node_modules/@openai/codex-linux-*/vendor/*/codex-resources/bwrap && \
    ln -s "$PWD/node_modules/.bin/codex-acp" /usr/local/bin/
COPY config.toml /etc/codex/config.toml
COPY --chmod=755 codex-acp-aviary /usr/local/bin/codex-acp-aviary
# Full access, since the session's sandbox is the sandbox: Codex's own
# sandbox creates namespaces, which the session's sandbox does not allow.
# Codex reads instructions for every session from AGENTS.md in its directory
# in the session home, and skills from that directory too. Its ACP adapter
# titles an MCP tool call "server: tool".
ENV INITIAL_AGENT_MODE=agent-full-access \
    AVIARY_HARNESS_COMMAND=codex-acp-aviary \
    AVIARY_INSTRUCTIONS_FILE=/home/.codex/AGENTS.md \
    AVIARY_SKILLS_DIR=/home/.codex/skills \
    AVIARY_MCP_TOOL_TITLE="{server}: {tool}"
USER 10000:10000

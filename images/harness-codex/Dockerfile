FROM aviary-harness-base:dev
LABEL org.opencontainers.image.title="Aviary harness for Codex" \
    org.opencontainers.image.description="The Codex CLI with its ACP adapter, for the sandboxes of Aviary. Not affiliated with OpenAI."
USER root
ARG NPM_CONFIG_REGISTRY
COPY package.json package-lock.json .npmrc /usr/local/lib/harness/
# Codex comes with the libraries of its voice mode and with a bubblewrap for its own
# sandbox, and uses neither here. The build context project is the repository.
RUN --mount=type=cache,target=/root/.npm --mount=type=tmpfs,target=/tmp \
    --mount=type=bind,from=project,source=images/licenses,target=/gather \
    cd /usr/local/lib/harness && npm ci && \
    rm -r node_modules/@openai/codex-linux-*/vendor/*/codex-resources/voice \
        node_modules/@openai/codex-linux-*/vendor/*/codex-resources/bwrap && \
    ln -s "$PWD/node_modules/.bin/codex-acp" /usr/local/bin/ && \
    npm ls --all --parseable > /tmp/packages && \
    sed -n -e '/@openai\/codex-linux-/d' -e 's|^.*/node_modules/\(.*\)$|\1 &|p' /tmp/packages | \
        sh /gather/gather.sh /licenses/harness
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

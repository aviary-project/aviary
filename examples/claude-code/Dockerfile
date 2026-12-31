# An image that runs Claude Code, which is not open source: build it for your own
# organization, and do not publish it. See "Claude Code" in
# docs/src/content/docs/operate/harness-images.md.
FROM aviary-harness-base:dev
USER root
ARG NPM_CONFIG_REGISTRY
COPY package.json package-lock.json .npmrc /usr/local/lib/harness/
RUN --mount=type=cache,target=/root/.npm \
    cd /usr/local/lib/harness && npm ci && \
    ln -s "$PWD/node_modules/.bin/claude-agent-acp" /usr/local/bin/
# Every session starts in bypassPermissions mode, in which Claude Code acts
# without asking, except for what only a person can answer, such as approving
# a plan. WebFetch does not check a host with api.anthropic.com first: the
# installation decides which hosts a session reaches.
COPY managed-settings.json /etc/claude-code/managed-settings.json
COPY --chmod=755 claude-agent-acp-aviary /usr/local/bin/claude-agent-acp-aviary
# No telemetry, error reports, update checks or feature flags. Claude Code
# reads instructions for every session from CLAUDE.md in its directory in the
# session home, and skills from that directory too. Its ACP adapter titles an
# MCP tool call "server: tool".
ENV CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    AVIARY_HARNESS_COMMAND=claude-agent-acp-aviary \
    AVIARY_INSTRUCTIONS_FILE=/home/.claude/CLAUDE.md \
    AVIARY_SKILLS_DIR=/home/.claude/skills \
    AVIARY_MCP_TOOL_TITLE="{server}: {tool}"
USER 10000:10000

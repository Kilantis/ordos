# Job image of the first workflows: git, curl, jq and Claude Code with its
# Agent Client Protocol adapter. Jobs run as the user node in /work.
FROM node:26-bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g @agentclientprotocol/claude-agent-acp@0.120.1 \
 && mkdir /work && chown node:node /work
USER node
WORKDIR /work

# Job image of the factory example: Node and Playwright browsers, Go, PostgreSQL
# server binaries, git, jq, python3, and the opencode and Claude Code agent CLIs.
# Jobs run as the non-root user pwuser in /work.
FROM mcr.microsoft.com/playwright:v1.65.2-noble

ARG GO_VERSION=1.27.4
ARG TARGETARCH
ARG OPENCODE_VERSION=1.19.6
ARG CLAUDE_CODE_VERSION=2.1.334

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl git jq python3 gcc libc6-dev postgresql \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz" | tar -xz -C /usr/local \
 && npm install -g "opencode-ai@${OPENCODE_VERSION}" "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force \
 && mkdir -p /work && chown pwuser:pwuser /work

ENV PATH="/usr/local/go/bin:/home/pwuser/go/bin:/usr/lib/postgresql/16/bin:${PATH}" \
    CGO_ENABLED=1 \
    GOTOOLCHAIN=local \
    PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
    DISABLE_AUTOUPDATER=1 \
    DISABLE_TELEMETRY=1 \
    DISABLE_ERROR_REPORTING=1 \
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    OPENCODE_DISABLE_AUTOUPDATE=1

USER pwuser
WORKDIR /work
RUN go version && node --version && postgres --version && opencode --version && claude --version

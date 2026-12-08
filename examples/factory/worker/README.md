# Worker image

The job image of the factory example. Jobs run in it as the non-root user
`pwuser` (home `/home/pwuser`), in `/work`.

| Component | Version |
| --- | --- |
| Base: `mcr.microsoft.com/playwright` (Ubuntu 24.04, Node, Chromium, Firefox, WebKit) | v1.65.2-noble |
| Go | 1.27.4 |
| opencode (`opencode-ai`) | 1.19.6 |
| Claude Code (`@anthropic-ai/claude-code`) | 2.1.334 |
| PostgreSQL server binaries (`initdb`, `pg_ctl`, `postgres`) | 16, Ubuntu package |
| git, jq, python3, curl, CA certificates, gcc | Ubuntu packages |

Browsers are in `/ms-playwright` (`PLAYWRIGHT_BROWSERS_PATH`). ordos passes
job commands only the variables a workflow declares, not the image's
environment: the factory's workflows set `PLAYWRIGHT_BROWSERS_PATH`,
`GOTOOLCHAIN` and `OPENCODE_DISABLE_AUTOUPDATE` themselves. Telemetry and
automatic updates of the agent CLIs are disabled. Jobs download the `ordosw`
helper themselves with curl.

The agent wrappers in `../definitions/assets/scripts/` run in this image:
`agent.sh` runs opencode and `code-agent.sh` runs Claude Code, both through
OpenRouter with the key in `OPENROUTER_API_KEY`.

Build it from `examples/factory/`:

```sh
docker build -t ordos-factory-worker:1 worker/
```

Versions are build arguments: `GO_VERSION`, `OPENCODE_VERSION` and
`CLAUDE_CODE_VERSION`.

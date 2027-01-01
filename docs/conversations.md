# Agent conversations

A conversation records the prompt, the agent's replies, any reasoning it
reports and its tool calls. You can follow a live conversation or
[upload a transcript](#upload-a-conversation).

ordos stores conversations separately from [logs](logs.md). They survive
ordinary run cleanup. **Deleting a trial also deletes its conversations.**

## Collect a conversation

Set `input: acp` on an `agent` command whose program speaks version 1 of the
[Agent Client Protocol](https://agentclientprotocol.com) (ACP) on
its standard input and output:

```yaml
image: my-agent-image
commands:
  - agent: agent-cli --acp
    input: acp
    prompt: |
      Review the supplied changes.
```

The worker opens one session in the directory the command starts in and sends
the prompt, after the [brief](formats.md#agent-brief). It then collects each
message and each use of a tool until the agent stops. The other ways to pass a
prompt, `stdin` and `env`, collect nothing.

| The agent | What ordos does |
|---|---|
| Requests permission | Grants it if the agent offers an allow option, otherwise cancels the request. |
| Asks for a file, a terminal or another service of the client | Declines the request. The agent can use resources in its container. |
| Replies or finishes a tool call | Adds a message. The log shows the answer and one line per tool. |
| Stops with `end_turn` | Closes its input. The command succeeds, whatever the exit status of the program. |
| Stops for another reason, or answers with an error | Fails the command, and with it the job. |
| Ends before answering | Fails the command, with the program's exit status when it is not zero. |

A program still running ten seconds after its agent stopped is asked to end, then
killed ten seconds later.

ordos does not provide MCP servers. Configure them in the image or a job file. Messages the agent attributes to the user and its plans are not kept.

### Choose the agent

Install the agent or its ACP adapter in the job image. Set `agent` to the
command that starts it. The worker exchanges one JSON message per line over
standard input and output.

| Agent | npm package | `agent` |
|---|---|---|
| Claude Code | `@agentclientprotocol/claude-agent-acp`, an adapter | `claude-agent-acp` |
| Codex | `@agentclientprotocol/codex-acp`, an adapter | `codex-acp` |
| OpenCode | `opencode-ai` | `opencode acp` |
| Gemini CLI | `@google/gemini-cli` | `gemini --acp` |

See the [ACP registry](https://agentclientprotocol.com/get-started/registry) for more agents.

**The worker answers permission requests automatically.** It selects `allow_once`
when available, otherwise `allow_always`. It cancels the request if neither is
offered. Limit the job's credentials, roles, mounted files and network access to
what the task needs.

An agent can refuse a command without sending a permission request. In that
case, the worker cannot approve it. Configure the agent to ask before each
command, or to run everything.

Claude Code asks in the mode `default`. Its modes `auto`, which it uses without
this setting, and `bypassPermissions` refuse some deletions, such as
`rm -rf "$DIR"/build`.

```yaml
image: my-agent-image
env:
  ANTHROPIC_API_KEY: {secret: anthropic-api-key}
  ANTHROPIC_MODEL: {variable: model-code}
  CLAUDE_CONFIG_DIR: /work/.agent
files:
  /work/.agent/settings.json: '{"permissions": {"defaultMode": "default"}}'
commands:
  - agent: claude-agent-acp
    input: acp
    prompt: {prompt: develop}
```

The following example gives Codex full access and explicitly allows shells,
`rm` and `sudo`:

```yaml
image: my-agent-image
env:
  OPENAI_API_KEY: {secret: openai-api-key}
  DEFAULT_AUTH_REQUEST: '{"methodId": "api-key"}'
  INITIAL_AGENT_MODE: agent-full-access
  CODEX_HOME: /work/.agent
files:
  /work/.agent/rules/default.rules: |
    prefix_rule(pattern=[["bash", "/bin/bash", "sh", "/bin/sh"]], decision="allow")
    prefix_rule(pattern=[["rm", "/bin/rm", "sudo"]], decision="allow")
commands:
  - agent: codex-acp
    input: acp
    prompt: {prompt: develop}
```

Set the provider and the model of every agent, so that it uses the intended
service. Without a model, OpenCode can send the prompt to a public one.

### Count the tokens

`tokens: true` adds what the agent consumed to the run, with the
[cost](reporting.md#model-prices) of the models that have a price:

```yaml
commands:
  - agent: claude-agent-acp
    input: acp
    tokens: true
    prompt: {prompt: develop}
```

Token reporting is off by default. It requires an agent that implements the
[ACP token usage proposal](https://agentclientprotocol.com/rfds/token-usage), such
as the adapters of Claude Code (0.120) and Codex (2.18). OpenCode 1.19 and Gemini
CLI 0.74 do not send their tokens.
The worker combines per-call `token_usage` updates with the session total in
`usage_update.cumulativeUsage`. It ignores the older `usage` field in prompt
responses because its scope varies between agents.

The worker sends one report per model when the agent stops, including after a
failure or cancellation. If a successful agent sends no consumption data, the
worker logs a warning. A missing or rejected report does not fail the job.
Reporting the same usage with `ordosw tokens` would count it twice.

- Match [model prices](reporting.md#model-prices) to the names the agent reports.
  For unnamed calls the worker uses the selected session model, or `unknown`
  for a subagent or a session without a selected model.
- As with [`ordosw tokens`](reporting.md#report-consumption), `input` includes
  cache reads (`cached-input`). Cache writes (`cache-write`) are separate.
- Tokens without an input or output classification count as `unclassified`.
  Categories without a price contribute nothing to the cost.

### Secrets and delivery

The worker hides the values of the job's secrets in messages, with the same
[limits](security.md#log-redaction) as in logs. It sends messages as they are
completed, so an open conversation can be followed. Delivery failures do not stop the job. When the server does not
answer, the worker keeps the messages and tries again. After two minutes without
success, it stops collecting that conversation.

## Content

| Role | Holds |
|---|---|
| `user` | What the agent was told, brief included. |
| `agent` | The agent's reply in Markdown. |
| `thought` | Reasoning the agent reported. |
| `tool` | A tool call with `title`, `kind`, `status`, `input` and `output`. |

Every conversation belongs to an element. The worker also records the run,
job and command. Messages can only be appended. Collection ends when the
agent stops or the job ends. A closed ACP conversation without a `stopReason`
indicates an interruption.

Each message can contain up to 128 KiB per text, tool input or tool output.
Titles, agent names, tool kinds and statuses are limited to 200 bytes each.
The project setting `lifecycle.limits.conversations.conversationMiB` limits
the total message content to 16 MiB by default. A message marked `truncated`
has shortened content. A conversation marked `truncated` omits later messages.
Uploads that exceed the limits are rejected.

## Read conversations

```sh
ordos conversations list --element ticket --id t-42
ordos conversations read CONVERSATION --follow
ordos conversations read CONVERSATION --json > conversation.jsonl
```

Open Dashboard → Conversations or look on the job, run or element page.
Conversations from
[trials](workflows.md#trials) appear in a list only when it selects their run,
their job run or the element type `trial`.

Listing requires `conversations.list`. Reading a conversation by ID requires
`conversations.get`. Every built-in role has both permissions. A conversation
can include the prompt and the contents of files the agent read. To restrict
access, [limit a role by element type](security.md#limit-a-role).

## Upload a conversation

```sh
ordos conversations upload chat.jsonl --title "Design of the import" --agent "coder 1.0" --element ticket --id t-42
ordos conversations upload notes.md --title "Pairing session" --run RUN
```

**Remove secrets before uploading.** The server stores the messages you
send without applying the worker's redaction rules.

Use `--run` to inherit a run's element, or specify an existing element with
`--element` and `--id`. Inside a job, omit both options to attach the upload
to that job. Uploading requires `conversations.create`, included in the
`user` and `operator` roles. Uploaded conversations are closed immediately.

Use a JSON array, an object with a `messages` array, or one JSON message per
line. The CLI recognizes `.json`, `.jsonl` and `.ndjson`. Use `--format messages`
for other extensions or for standard input (`-`). Plain text becomes one or
more agent messages, each at most 128 KiB. Both the input file and the
encoded upload request must fit within 100 MiB.

```json
{"role": "user", "text": "Why does the import fail?", "at": "2026-01-02T10:00:00Z"}
{"role": "tool", "tool": {"title": "Read import.go", "kind": "read", "status": "completed", "output": "package main"}}
{"role": "agent", "text": "It reads the file twice."}
```

`at` is optional. The CLI rejects unknown message fields.

## Delete conversations

There is no API to delete individual conversations. Configure
[lifecycle rules](configuration.md#lifecycle) with `kind: conversations`
to remove them automatically. No such rules are enabled by default.

```yaml
rules:
  - {kind: conversations, elementClosedFor: 90d}
  - {kind: conversations, entryUnchangedFor: 30d, sizeOver: 5MiB}
```

Only closed conversations are eligible. If a conversation belongs to a run,
the run must have finished or already been removed. Trial deletion also
removes its conversations, regardless of these rules.

## Storage

The worker numbers messages so the server can ignore duplicates on retry.
The server stores live messages in SQLite. After the conversation closes,
a background task replaces the rows with a JSON Lines file in project storage.
If messages are missing, the server keeps the rows and logs an error.
Uploads go directly to project storage.

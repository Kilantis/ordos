# Conversations of agents

A conversation is what an agent was told, what it answered and thought, and the
tools it used. ordos keeps conversations apart from [logs](logs.md): they hold
messages rather than lines of output, and they outlive the run they come from.

ordos gets a conversation in two ways. The worker collects it while it instructs
an agent through the [Agent Client Protocol](https://agentclientprotocol.com)
(ACP), or someone [uploads](#upload-a-conversation) one that was kept elsewhere.

## Collect a conversation

Set `input: acp` on an `agent` command whose program speaks version 1 of ACP on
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
| Asks for a permission | Grants it. The job's container, roles and `access` limit what the agent can do. |
| Asks for a file, a terminal or another service of the client | Refuses: the agent uses those of its container. |
| Answers, or ends a use of a tool | Adds a message. The log shows the answer and one line per tool. |
| Stops with `end_turn` | Closes its input. The command succeeds, whatever the exit status of the program. |
| Stops for another reason, or answers with an error | Fails the command, and with it the job. |
| Ends before answering | Fails the command, with the program's exit status when it is not zero. |

A program still running ten seconds after its agent stopped is asked to end, then
killed ten seconds later.

ordos passes no MCP server to the agent. Configure them in its image or in a file
of the job. Messages the agent attributes to the user and its plans are not kept.

The worker hides the values of the job's secrets in messages, with the same
[limits](security.md#log-redaction) as in logs. It sends messages as they are
completed, so an open conversation can be followed. A job goes on when its
conversation cannot be delivered or ordos refuses it. When the server does not
answer, the worker keeps the messages and tries again. After two minutes without
success, it stops collecting that conversation.

## Content

| Role | Holds |
|---|---|
| `user` | What the agent was told, brief included. |
| `agent` | An answer of the agent, in Markdown. |
| `thought` | Reasoning the agent reported. |
| `tool` | A use of a tool: `title`, `kind`, `status`, `input` and `output`. |

A conversation belongs to an element, and to a job of a run when a worker
collected it. It also has a title and the name of the agent, when the agent gives
them. It only grows, and accepts nothing more once it is closed. It closes when
the agent stops or when the job ends. `stopReason` says why the agent stopped; a
collected conversation without one was interrupted.

Each text field in a message can hold up to 128 KiB. The project setting
`lifecycle.limits.conversations.conversationMiB` limits the total size of the
texts to 16 MiB by default. The worker marks a shortened message or conversation
as `truncated`. Uploads that exceed either limit are refused.

## Read conversations

```sh
ordos conversations list --element ticket --id t-42
ordos conversations read CONVERSATION --follow
ordos conversations read CONVERSATION --json > conversation.jsonl
```

In the interface, Dashboard → Conversations lists them all. The pages of a job,
a run and an element show theirs. The conversations of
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

The conversation belongs to a run, which gives its element, or to an element
ordos knows. In a job, `ordos` attaches it to the job when neither is given. An
upload requires `conversations.create`, which the `user` and `operator` roles
have. It is complete and cannot be changed.

A `.json`, `.jsonl` or `.ndjson` file holds messages, in a list, in the `messages`
of an object, or one per line. `--format messages` says the same of a file with
another name or of the standard input. Any other text becomes one message of the
agent, or several when it is longer than 128 KiB.

```json
{"role": "user", "text": "Why does the import fail?", "at": "2026-01-02T10:00:00Z"}
{"role": "tool", "tool": {"title": "Read import.go", "kind": "read", "status": "completed", "output": "package main"}}
{"role": "agent", "text": "It reads the file twice."}
```

`at` is optional. Fields that messages do not have are refused.

## Delete conversations

No route deletes a conversation: only the project's
[lifecycle](configuration.md#lifecycle) does, with rules of the kind
`conversations`. There is none by default.

```yaml
rules:
  - {kind: conversations, elementClosedFor: 90d}
  - {kind: conversations, entryUnchangedFor: 30d, sizeOver: 5MiB}
```

A rule matches conversations that have ended and whose run has finished. Deleting
a run leaves its conversations; deleting a trial deletes them.

## Storage

The messages of an open conversation are rows in the database. Once it is closed,
the server moves them in the background to one JSON Lines file, stored like the
other files of the project. Reads give the same pages before and after.

The worker numbers its messages. The server ignores those it already has, so a
batch sent again after a network failure adds nothing.

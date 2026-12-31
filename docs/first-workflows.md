# Deploy your first workflows

This guide connects ordos to one of your tools and runs an AI agent on its
events. You need a running server that starts jobs, and the `ordos` command
signed in with the role `operator`. [Getting started](getting-started.md) covers
both. Run the commands from a checkout of ordos.

## Choose an example

[`examples/first-workflows/`](../examples/first-workflows/) has one folder per
tool:

| Your tool | Folder | What the workflow does |
|---|---|---|
| GitHub | [`github`](../examples/first-workflows/github/) | `review`: reads each pull request and comments on it |
| GitLab | [`gitlab`](../examples/first-workflows/gitlab/) | `review`: reads each merge request and comments on it |
| Gitea | [`gitea`](../examples/first-workflows/gitea/) | `review`: reads each pull request and comments on it |
| ordos-board | [`ordos-board`](../examples/first-workflows/ordos-board/) | `questions`: reads each new intent and asks what is missing from it |

Each folder is written for its tool and holds two files: `trigger.yaml` says
which events start a run, and `workflow.yaml` says what the job does. They are a
starting point: copy the one you need into a repository of yours, then change
it.

```sh
cp -r examples/first-workflows/github ../my-workflows
```

For GitLab or Gitea, set the address of your server in `workflow.yaml`
(`GITLAB_URL` or `GITEA_URL`).

The tool must reach ordos, and the jobs must reach the tool. GitHub.com and
GitLab.com need a public address for ordos.

## Build the job image

The jobs run Claude Code with its Agent Client Protocol adapter, plus Git, curl
and jq. Build the image on the Docker host of ordos:

```sh
docker build -t first-workflows-agent:1 examples/first-workflows/agent
```

With Kubernetes, push the image to your registry and set its name as `image` in
`workflow.yaml`. To use another agent, see [Choose the agent](conversations.md#choose-the-agent).

## Store the secrets

The agent needs an [Anthropic API key](https://console.anthropic.com/settings/keys).
Give it a spending limit. `read -rs` keeps what you paste out of the screen and
of the shell history:

```sh
read -rs VALUE && printf '%s' "$VALUE" | ordos secrets put anthropic-api-key --file -
```

For ordos-board, continue with [Connecting ordos-board](ordos-board.md): it lets
the jobs call the board and the board call ordos, and tells you when to deploy
the workflow. Then come back to [Watch the first run](#watch-the-first-run).

A forge needs two more secrets: a token, with which the job reads the code and
writes its comment, and a password shared with the webhook.

| Forge | Token | Its secret | Webhook secret |
|---|---|---|---|
| GitHub | A fine-grained token limited to the repository, with **Contents** (read) and **Pull requests** (read and write) | `github-token` | `github-hook` |
| GitLab | A project access token, or the token of a dedicated account, with the scope `api` | `gitlab-token` | `gitlab-hook` |
| Gitea | The token of a dedicated account, with **repository** (read) and **issue** (read and write) | `gitea-token` | `gitea-hook` |

For GitHub:

```sh
read -rs VALUE && printf '%s' "$VALUE" | ordos secrets put github-token --file -
HOOK_SECRET=$(openssl rand -hex 32)
printf '%s' "$HOOK_SECRET" | ordos secrets put github-hook --file -
echo "$HOOK_SECRET"    # to paste in the webhook
```

## Deploy the workflow

ordos refuses a workflow whose secrets do not exist yet. Look at what changes,
then publish:

```sh
ordos apply ../my-workflows --dry-run
ordos apply ../my-workflows
```

ordos now receives the events of your tool. Run `ordos apply` again after each
change of the files. The other workflows of the project stay as they are.

## Add the webhook

In the repository's settings, add a webhook:

| Forge | Address | Secret | Events |
|---|---|---|---|
| GitHub | `https://ordos.example.net/api/v1/hooks/github`, content type `application/json` | The value of `github-hook` | **Pull requests** only |
| GitLab | `https://ordos.example.net/api/v1/hooks/gitlab` | The value of `gitlab-hook`, as **Secret token** | **Merge request events** |
| Gitea | `https://ordos.example.net/api/v1/hooks/gitea`, content type `application/json` | The value of `gitea-hook` | **Pull Request** and **Pull Request Synchronized** |

## Watch the first run

Open a pull request, or create an intent on the board. In ordos:

- **Runs** shows the run, its log and its cost when the model has a
  [price](reporting.md#model-prices).
- **Conversations** shows what the agent was told, said and did, while it works.
- **Elements** groups the runs of the same pull request or intent.
- **Received calls** shows each event and the trigger it matched.

The comment then appears in your tool. A new commit on the pull request starts
another review.

| Symptom | Check |
|---|---|
| **Received calls** stays empty | The webhook's address, and its delivery history in your tool. An answer 403 means that the secrets differ. A self-managed GitLab or Gitea refuses private addresses until its administrator allows them. |
| The tool refuses the certificate of ordos | The tool must trust the [generated CA](security.md#trusting-the-generated-ca), or ordos needs a certificate from a public authority. |
| A call is received but starts nothing | Drafts, and pull requests from a fork, start nothing. The conditions are in `trigger.yaml`. |
| The run fails before the agent starts | Its log: the job must reach the tool, and the token must read the repository. |
| The run fails on the agent | The key, its credit, and the name of the model in `ANTHROPIC_MODEL`. |

## Make it yours

- **Change the instructions.** The prompt is at the end of `workflow.yaml`. Say
  what matters in your code. See [Writing agent instructions](agent-instructions.md).
- **Try a change first.** A [trial](operations.md#try-a-draft) runs a draft on a
  past event, without publishing it. Its job can still write to your tool.
- **Limit the agent.** It reads what other people wrote and holds the token of
  the forge. Keep that token to one repository, and read the
  [threat model](security.md#threat-model-for-agent-jobs) before you accept
  changes from people you do not know.
- **Use several forges or repositories.** The three `review` workflows have the
  same `id`: rename it to keep two of them. The run's element is the repository's
  name and the number, in at most 40 characters. When two repositories have the
  same name, add the owner in `identifier`.
- **Connect another tool.** Any tool that sends webhooks can start a workflow:
  see [Triggers](formats.md#triggers). The job calls the tool's API with a token
  you store as a secret.
- **Go further.** [From idea to delivery](delivery-flow.md) shows workflows that
  follow a request from its first draft to its deployment.

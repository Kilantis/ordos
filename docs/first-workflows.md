# Deploy your first workflows

Use a webhook to start an AI agent whenever someone opens a pull request,
opens a merge request or creates an intent. You need a server that can run
jobs and the `ordos` CLI signed in with the `operator` role. Follow
[Getting started](getting-started.md) to set up both. Run the commands below
in Bash from the root of your ordos checkout.

## Choose an example

[`examples/first-workflows/`](../examples/first-workflows/) has one folder per
tool:

| Your tool | Folder | What the workflow does |
|---|---|---|
| GitHub | [`github`](../examples/first-workflows/github/) | `review`: reads each pull request and comments on it |
| GitLab | [`gitlab`](../examples/first-workflows/gitlab/) | `review`: reads each merge request and comments on it |
| Gitea | [`gitea`](../examples/first-workflows/gitea/) | `review`: reads each pull request and comments on it |
| ordos-board | [`ordos-board`](../examples/first-workflows/ordos-board/) | `questions`: reads each new intent and asks what is missing from it |

Each folder contains two files. `trigger.yaml` selects the events that start a
run. `workflow.yaml` defines the job. Copy the folder for your tool so you can
edit the example. The commands below use GitHub.

```sh
cp -r examples/first-workflows/github ../my-workflows
```

For GitLab or Gitea, set the address of your server in `workflow.yaml`
(`GITLAB_URL` or `GITEA_URL`).

Your tool must be able to send webhooks to ordos, and the job containers must
be able to call the tool's API. GitHub.com and GitLab.com need a public HTTPS
address for ordos.

## Build the job image

Build the image and push it to the registry that the Docker Compose example
runs on your machine. The image includes Git, curl, jq and Claude Code with its
Agent Client Protocol adapter.

```sh
docker build -t localhost:5001/first-workflows-agent:1 examples/first-workflows/agent
docker push localhost:5001/first-workflows-agent:1
```

If ordos uses another cluster, push the image to a registry that cluster can
pull from, then change `image` in `workflow.yaml`. To use another agent, see
[Choose the agent](conversations.md#choose-the-agent).

## Store the secrets

The agent needs an [Anthropic API key](https://console.anthropic.com/settings/keys).
Set a spending limit. Run this command, paste the key and press Enter.
Bash's `read -rs` hides the key as you type and keeps it out of shell history.

```sh
read -rs VALUE && printf '%s' "$VALUE" | ordos secrets put anthropic-api-key --file -
```

For ordos-board, follow [Connecting ordos-board](ordos-board.md) to configure
authentication in both directions and deploy the workflow. Then return to
[Watch the first run](#watch-the-first-run).

For GitHub, GitLab or Gitea, store two more secrets. The job uses an API token
to read the repository and post its review. ordos uses a shared secret to
authenticate the webhook.

| Forge | Required token permissions | Token secret name | Webhook secret name |
|---|---|---|---|
| GitHub | A fine-grained token limited to the repository, with **Contents** (read) and **Pull requests** (read and write) | `github-token` | `github-hook` |
| GitLab | A project access token, or the token of a dedicated account, with the scope `api` | `gitlab-token` | `gitlab-hook` |
| Gitea | The token of a dedicated account, with **repository** (read) and **issue** (read and write) | `gitea-token` | `gitea-hook` |

Run the first command, paste your token and press Enter. For GitLab or
Gitea, substitute the secret names from the table. Copy the generated webhook
secret for the next step.

```sh
read -rs VALUE && printf '%s' "$VALUE" | ordos secrets put github-token --file -
HOOK_SECRET=$(openssl rand -hex 32)
printf '%s' "$HOOK_SECRET" | ordos secrets put github-hook --file -
echo "$HOOK_SECRET"    # to paste in the webhook
```

## Deploy the workflow

All referenced secrets must exist before ordos can publish the workflow.
Preview the changes, then apply them.

```sh
ordos apply ../my-workflows --dry-run
ordos apply ../my-workflows
```

The endpoint is now ready to receive webhooks. Run `ordos apply` again after
editing the files. Other workflows with different IDs stay unchanged.

## Add the webhook

In the repository settings, add a webhook for your forge. Replace
`https://ordos.example.net` with your server's public address, including the
port if needed.

| Forge | Address | Secret | Events |
|---|---|---|---|
| GitHub | `https://ordos.example.net/api/v1/hooks/github`, content type `application/json` | The value of `github-hook` | **Pull requests** only |
| GitLab | `https://ordos.example.net/api/v1/hooks/gitlab` | The value of `gitlab-hook`, as **Secret token** | **Merge request events** |
| Gitea | `https://ordos.example.net/api/v1/hooks/gitea`, content type `application/json` | The value of `gitea-hook` | **Pull Request** and **Pull Request Synchronized** |

## Watch the first run

Open a non-draft pull or merge request from a branch in the same repository,
or create an intent on the board. Follow the event in ordos.

- **Received calls** shows the event and which trigger matched it.
- **Runs** shows the run, its log and its cost if you configured a
  [model price](reporting.md#model-prices).
- **Conversations** shows the agent's instructions, replies and tool calls as
  it works.
- **Elements** groups runs for the same pull request, merge request or intent.

When the job finishes, look for its comment on the request or intent. Push
another commit to the source branch to start a new review.

| Symptom | What to check |
|---|---|
| **Received calls** stays empty | Check the webhook URL and delivery history. HTTP 403 means authentication failed. For private addresses, check whether your GitLab or Gitea administrator allows webhook deliveries to that network. |
| The sender rejects the ordos certificate | Configure the sender to trust the [generated CA](security.md#trusting-the-generated-ca) or use a publicly trusted certificate for ordos. |
| A call arrives but no run starts | Check the conditions in `trigger.yaml`. The review examples skip drafts and requests from forks. |
| The run fails before the agent starts | Check the job log for connection errors and confirm that the token grants read access to the repository. |
| The agent fails | Check the API key, available credit and model name in `ANTHROPIC_MODEL`. |

## Make it yours

- **Change the instructions.** The prompt is at the end of `workflow.yaml`. Say
  what matters in your code. See [Writing agent instructions](agent-instructions.md).
- **Try a change first.** A [trial](operations.md#try-a-draft) runs a draft on a
  past event, without publishing it. Its job can still write to your tool.
- **Limit the agent's access.** The agent reads contributions while it has
  access to your token. Restrict the token to one repository and read the
  [threat model](security.md#threat-model-for-agent-jobs) before reviewing
  untrusted contributions.
- **Use several forges or repositories.** All three review workflows use
  `id: review`. Give each workflow a unique ID before deploying them together.
  The examples combine the repository name and request number into an element
  ID. If repositories share a name, include the owner in `identifier`. Keep the
  normalized ID within 40 characters or the trigger will reject it.
- **Connect another tool.** Any tool that sends webhooks can start a workflow:
  see [Triggers](formats.md#triggers). The job calls the tool's API with a token
  you store as a secret.
- **Go further.** [From idea to delivery](delivery-flow.md) shows workflows that
  follow a request from its first draft to its deployment.

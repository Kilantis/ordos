# The factory: a complete ordos example

The factory is a small software factory that runs on one computer. People
describe what they want on ordos-board; ordos runs AI agents in containers that
refine the request, code it, prove it with screenshots, open a pull request in
Gitea, merge it and deploy the application. The application is **Rooms**, a
meeting-room booking app (Go, PostgreSQL, React), in [`app/`](app/).

One `docker compose up -d` starts everything:

```text
 browser ──► ordos-board ── webhooks ──► ordos ── starts jobs ──► worker containers
   │         (intents,                  (workflows,              (opencode, Claude Code,
   │          brainstorming)             knowledge, memory)        Playwright, Go, Node)
   │              ▲                          ▲                         │
   │              └─────── jobs read and write intents, comments, proofs ┘
   │                                         │                         │
   ├──► Gitea ── pull request comments ──────┘          clone, push, pull requests
   │      ▲                                                            │
   │      └────────────────────────────────────────────────────────────┘
   │      │ main
   │      ▼
   └──► Rooms ◄── PostgreSQL         The rooms service deploys each new commit of main.
```

| Service | Role |
|---|---|
| `ordos` | Runs the workflows. Built from this checkout. Starts jobs on the host's Docker. |
| `identity` | ordos-identity provides browser sign-in to ordos and the board over OpenID Connect. |
| `board` | ordos-board: intents, their states, comments, proofs and Brainstorming topics. Built from source. |
| `gitea` | The Git server: repository `factory/rooms`, pull requests and their comments. |
| `rooms` | Follows `main` in Gitea, builds each new commit and runs it. |
| `postgres` | Rooms's database. |
| `worker` | Builds the job image `ordos-factory-worker:1` (see [`worker/`](worker/)), then exits. |
| `init` | Generates the master key and stores the password on first start, and writes the ordos, identity and board configurations from `.env`. |
| `setup` | Configures ordos, the board and Gitea, and deploys the workflows in [`definitions/`](definitions/). It runs at every `up` and changes only what differs. |

## Prerequisites

- Docker with the Compose plugin, on Linux or macOS. ordos starts the job
  containers through the Docker socket `/var/run/docker.sock`.
- An [OpenRouter](https://openrouter.ai) API key. Every agent goes through
  OpenRouter. Taking one small intent through every state costs about
  0.30 US dollars with the default models.
- 8 GB of RAM for Docker (12 GB is comfortable), 4 CPUs, and 25 GB of free disk:
  the job image is about 6 GB, and the first build compiles ordos and the board.
- Checkouts of `kilantis-tech` and an OIDC-capable `ordos-board` next to
  `ordos`. Compose builds Identity from `../../../kilantis-tech/apps/ordos-identity`
  relative to `examples/factory`. For other locations, set `ORDOS_IDENTITY_SOURCE`
  and `ORDOS_BOARD_SOURCE` in `.env` to build context paths or Git URLs.
- Network access for the first build to download packages from npm,
  the Go module proxy, crates.io and Docker Hub.
- Free ports on 127.0.0.1: 8443, 8444, 9443, 3000 and 8080. To use others, see
  [Addresses and ports](#addresses-and-ports).

## Start

```sh
cd examples/factory
cp .env.example .env        # then set OPENROUTER_API_KEY in .env
docker compose up -d
docker compose logs -f setup
```

The first start builds the images, which takes 15 to 30 minutes. The setup
ends with the addresses and the password:

```text
The factory is ready.

  ordos-board  https://board.localhost:8443   OpenID Connect for alice, ben, david, admin via API
  ordos        https://ordos.localhost:8444   OpenID Connect for alice, clara, david, admin via API
  identity     https://identity.localhost:9443/.well-known/openid-configuration
  Gitea        http://git.localhost:3000    sign in as alice, ben, gitea-admin; ...
  Rooms        http://rooms.localhost:8080   deployed from main within a few minutes; ...

  ordos, identity, board and Gitea password: demo12345678
  Rooms demonstration password: demo12345678
```

Browsers resolve every `*.localhost` name to your computer, so these addresses
need no DNS or hosts file. The default password is `demo12345678`.
`FACTORY_PASSWORD` changes the setup-created accounts on first start, but not
Rooms's public demonstration accounts; see [Accounts](#accounts).

ordos, identity and the board serve HTTPS with certificates from their own certificate
authorities. Accept the browser warning, or import their CA certificates as
trusted authorities:

```sh
curl -k https://ordos.localhost:8444/api/v1/ca >ordos-ca.pem
curl -k https://board.localhost:8443/api/v1/ca >board-ca.pem
docker compose cp ordos:/run/factory/identity-ca.pem ./identity-ca.pem
```

### Sign in with OpenID Connect

Wait for `setup` to finish and check the identity certificate using the
[discovery
document](https://identity.localhost:9443/.well-known/openid-configuration).
Open [ordos](https://ordos.localhost:8444/sign-in) or
[ordos-board](https://board.localhost:8443/sign-in), choose **Login** and use
the factory password. Test each row in a fresh private browser session. Start
with an allowed application and then choose **Login** in the other one in the
same browser.

| Identity | ordos account and role | Board account and role |
| --- | --- | --- |
| `alice` | `oidc-alice` · viewer | `alice` · editor |
| `ben` | Access denied | `ben` · editor |
| `clara` | `oidc-clara` · viewer | Access denied |
| `david` | `oidc-david` · operator | `david` · admin |

Edit [users.yaml](users.yaml) to provision identities and local roles.
See [Factory users and OIDC access](../../docs/factory-users.md) for examples,
updates and revocation. David has administrative access with the shared demo
password. Keep the Factory isolated.

Alice and David each sign in once. For Ben and Clara the second application refuses to
open a session. Choose **Login** again after a refusal to enter another
account.

To test logout, sign out in the application and confirm **Sign out** on
Identity. The browser returns to that application's `/sign-in` page.
Choose **Login** again and check that Identity asks for credentials.
Even if the confirmation is interrupted, the application requests fresh
authentication on the next attempt in that browser. Other applications
keep their existing local sessions.

Each application maps selected subjects to existing local users and manages its
own groups and roles. Reserve the listed IDs for the demo. The browser
interfaces offer only **Login** through Identity. The two local administrators
remain available through the API for setup. Use `david` for browser administration. The
provider has separate client secrets and exact callbacks at `ORDOS_URL` and
`BOARD_URL` followed by `/api/v1/auth/oidc/callback`. The signing key persists
in `identity-data`. Restarting identity clears its in-memory sessions.

For an existing factory, check the source paths in `.env` and run
`docker compose up -d --build` with the existing volumes. The identity
endpoint is loopback-only even when other services use a reverse proxy.
Use a browser on the Docker host. After changing `ORDOS_URL`, `BOARD_URL`
or `IDENTITY_PORT`, reload the generated configurations with

```sh
docker compose up -d --force-recreate init identity ordos board
```

### Accounts

| Where | Account | Can |
|---|---|---|
| ordos-board | `alice`, `ben` | Editors: write intents, move them, comment, brainstorm. |
| ordos-board | `david` (OIDC), `admin` (API) | Administrator: process, webhooks, accounts. |
| ordos via ordos-identity | `alice`, `clara` | Viewers through `oidc-alice` and `oidc-clara`. |
| ordos | `david` (OIDC), `admin` (API) | Operator: runs, logs, definitions, knowledge and memory. |
| Gitea | `alice`, `ben` | Write access to `factory/rooms`: review and comment pull requests. |
| Gitea | `gitea-admin` | Administrator. The factory itself works as `factory`. |
| Rooms | `alice`, `ben`, `chloe` (employees), `sam` (facilities) | The demonstration accounts of the app; the password is in [`app/AGENTS.md`](app/AGENTS.md). |

The local admins, identity, board and Gitea demo users use `FACTORY_PASSWORD`, or
`demo12345678` by default. Rooms keeps its fixed demonstration password
`demo12345678`; `FACTORY_PASSWORD` does not change it. Rooms also exposes the
demonstration credentials and reset endpoint without authentication. Keep the
factory on a trusted network; changing the setup password does not secure Rooms
for public access.

## Walk one intent through the factory

The board's process has seven states. People move an intent forward; ordos ends
Refinement, Develop and Deliver. Each move into Refinement, Develop or Deliver,
each comment and each Brainstorming message sends a webhook to ordos, which
starts the matching workflow.

| State | Key | What happens | Who moves it on |
|---|---|---|---|
| Draft | `draft` | An idea, written on the board or created by **brainstorming**. | A person, to Refinement |
| Refinement | `refinement` | **refine** shapes the intent (context, expected behavior, acceptance criteria, out of scope) and writes each blocking question as an open section. | ordos, to Intent review |
| Intent review | `intent-review` | A person rereads the intent and answers in comments; **intent-comments** updates it. | A person, to Develop |
| Develop | `develop` | **develop** codes the intent with Claude Code, writes proof scenarios, runs the tests and the proof (one fix round), pushes `intent/rooms-n`, opens the pull request and files the proof. | ordos, to Review |
| Review | `review` | A person reads the pull request and the proof. A comment on the intent goes to **intent-comments**, which may change the code; a comment on the pull request goes to **review-comments**. | A person, to Deliver |
| Deliver | `deliver` | **deliver** merges the pull request (updating it with main first), waits until Rooms runs the merged commit, closes the intent's element, then publishes the repository guide and the intent to the knowledge. | ordos, to Done |
| Done | `done` | **dreaming** rereads the intent, its conversation and the pull request review, and consolidates the agents' memory. | — |

Every night, **dreaming-batch** also consolidates the notes of every intent
that changed since its previous run; see [Nightly batch dream](#nightly-batch-dream).

A comment can ask ordos to move an intent back: from Intent review to Draft or
Refinement, and from Review to Draft, Refinement, Intent review or Develop.
Moving back to Refinement or Develop starts that work again. A pull request in
conflict with main sends the intent back to Develop; a deployment that does not
come up sends it back to Review.

Try it:

1. **Brainstorm.** On the board, open **Brainstorming**, start a topic as
   `alice` and ask for a small feature, for example: "Could we add a simple
   view of my bookings for next week? If it is small, please create the
   intent." Within a minute the factory answers, cites where each fact comes
   from (the repository guide in the knowledge, the code) and creates the
   intent `ROOMS-1` in Draft.
2. **Refine.** Move `ROOMS-1` to Refinement. About a minute later, the intent
   has its sections, a comment lists the open questions, and the intent is in
   Intent review.
3. **Answer.** Comment on the intent, for example "In the Next week view, hide
   cancelled bookings." The factory answers and updates the intent.
4. **Develop.** Move the intent to Develop. After 5 to 15 minutes, the
   intent's **Proof** tab shows the scenarios with screenshots, a comment links
   the pull request in Gitea, and the intent is in Review.
5. **Review.** In Gitea, sign in as `alice` and comment on the pull request,
   for example "Please name the choice Next week (Mon–Fri)." The factory
   changes the code, proves it again, pushes and answers on the pull request.
6. **Deliver.** Move the intent to Deliver. The factory merges the pull
   request; the `rooms` service builds and deploys the new `main`; once
   <http://rooms.localhost:8080/api/health> reports the merged commit, the
   intent moves to Done. Dreaming then comments what the factory keeps in its
   memory.

## Where to look

- **ordos** (<https://ordos.localhost:8444>): **Runs** lists every run with its
  steps, logs and token cost. **Elements** has a page per intent and topic:
  its links, refinement, code, proof and delivery, and counters. **Received
  calls** shows each webhook and the triggers it matched. **Knowledge** and
  **Memories** show what the agents search and remember.
- **ordos-board** (<https://board.localhost:8443>): the intents, their comments
  and Proof tab, the runs ordos reports, and Brainstorming.
- **Gitea** (<http://git.localhost:3000/factory/rooms>): the branches
  `intent/rooms-n`, the pull requests and their comments.
- **Rooms** (<http://rooms.localhost:8080>): the application as delivered;
  `docker compose logs -f rooms` shows each deployment.

## The definitions

[`definitions/`](definitions/) is an ordos [definitions folder](../../docs/formats.md#definitions-folders):

| Path | Content |
|---|---|
| `project.yaml`, `prompts/` | The context every agent receives, and the element pages of intents and topics. |
| `variables.yaml` | The models, the Gitea owner and the repository. |
| `triggers/board.yaml` | The board's webhooks, authenticated with the board's signed token. |
| `triggers/gitea.yaml` | Gitea's pull request comments, signed with the shared secret `gitea-hook`. It finds the intent from the branch `intent/rooms-n`, or from a title starting with `ROOMS-n:`, and ignores the `factory` account. |
| `triggers/maintenance-shedule.yaml` | Starts the maintenance log workflow at 08:00 every day in Europe/Paris. |
| `triggers/dreaming-schedule.yaml` | Starts the batch dream at 03:00 every night in Europe/Paris. |
| `workflows/` | `brainstorming`, `refine`, `intent-comments`, `develop`, `review-comments`, `deliver`, `dreaming`, `dreaming-batch`, `knowledge` and `maintenance-log`. |
| `assets/scripts/` | What jobs run: `agent.sh` (opencode), `code-agent.sh` (Claude Code), `board.py` (the board's API), `forge.py` (Gitea's API and Git), `memory.sh` (knowledge and memory: `write` and `forget` change only the revision the job read, and refuse with status 3 a note changed since; `elements` and `dump-element` read the notes of every intent for the batch dream), `steps.sh` (shared steps). |

Jobs start in `ordos-factory-worker:1` and fetch the scripts from the
definitions' assets. Comments written by the factory start nothing: jobs answer
only when the newest message is a person's.

The setup stores these in ordos: the secrets `openrouter-api-key`,
`gitea-token` (the `factory` account's token) and `gitea-hook`, and the project
variables `board-url`, `app-url` and `forge-url` (addresses people open),
`board-api`, `app-api` and `forge-api` (addresses jobs call), and
`ordos-board-ca`.

### Daily maintenance schedule

The factory setup publishes [`maintenance-shedule`](definitions/triggers/maintenance-shedule.yaml)
and its subscriber [`maintenance-log`](definitions/workflows/maintenance-log/workflow.yaml)
with the other definitions. Every day at 08:00 in `Europe/Paris`, ordos queues
a run on `maintenance/daily`. The job uses the factory worker image and
writes `Daily maintenance workflow ran.` to its log.

In the published **Definitions → Triggers → maintenance-shedule** view, check
the next occurrence and open a run from its occurrence history. To see the
log immediately, use the ordos CLI connected to the factory.

```sh
ordos run start maintenance-log --element maintenance --id daily
```

Open that run's `log` job to see the message. An existing factory on an
older ordos build can load these definitions after rebuilding from this
checkout with `docker compose up -d --build` in `examples/factory`.

### Nightly batch dream

The per-intent dream merges a delivered intent's notes into the agents'
habits, the project memory, and withdraws them. It misses an intent whose
dream failed, notes kept or written after it, and intents still in progress.
[`dreaming-batch`](definitions/workflows/dreaming-batch/workflow.yaml), started
by [`dreaming-schedule`](definitions/triggers/dreaming-schedule.yaml) at 03:00
in `Europe/Paris` on `dreaming/batch`, catches them:

1. It lists the intents whose notes changed since its watermark, the time of
   the latest change it consolidated, kept in `workflow/batch/watermark.txt`.
   With none, the run ends without calling a model.
2. It dumps the habits and the notes of the 20 least recently changed of
   these intents, with the keys changed since the watermark.
3. The agent merges what changed into the habits, the other notes serving as
   context. The intents' notes stay as they are: the job declares
   `access.read.memoryElements: [intent]`, which reads every intent's memories
   and writes none.
4. The watermark moves to the latest change of the lot. When more intents
   wait, the step runs again, up to five lots a run; the next run takes the
   rest.

It shares the `dreaming` concurrency group with the per-intent dream, so only
one of them rewrites the habits at a time. To run it now:

```sh
ordos run start dreaming-batch --element dreaming --id batch
```

### Change the models

Each task has its variable in [`definitions/variables.yaml`](definitions/variables.yaml):

| Variable | Task | Default |
|---|---|---|
| `model-brainstorming` | Answer Brainstorming topics | `openrouter/anthropic/claude-haiku-5.5` |
| `model-refine` | Refine intents | `openrouter/anthropic/claude-sonnet-5.5` |
| `model-comments` | Answer intent comments outside Review | `openrouter/anthropic/claude-haiku-5.5` |
| `model-code` | Develop, and intent comments in Review (Claude Code) | `anthropic/claude-sonnet-5.5` |
| `model-review` | Answer pull request comments (Claude Code) | `anthropic/claude-sonnet-5.5` |
| `model-dream` | Dreaming | `openrouter/anthropic/claude-haiku-5.5` |
| `model-dream-batch` | Nightly batch dream (Claude Code) | `anthropic/claude-sonnet-5.5` |

opencode takes any OpenRouter model id with the prefix `openrouter/`. Claude
Code takes an Anthropic model id from OpenRouter, without prefix. When
`CLAUDE_CODE_OAUTH_TOKEN` in `.env` holds a Claude account token, printed by
`claude setup-token`, Claude Code uses that account instead of OpenRouter, with
the same model ids. Edit the file, then
deploy again:

```sh
docker compose up -d
```

The setup publishes the changed definitions as a new version. You can also
edit the variables in ordos under **Definitions**, in a draft, then publish it;
the next `up` replaces them with the file's values. The setup records the
prices of the default models in ordos, so runs show their cost; add the prices
of other models under **Model prices**.

## Addresses and ports

`.env` sets the addresses people open and the published ports; see
[`.env.example`](.env.example).

| Variable | Default | Use |
|---|---|---|
| `ORDOS_URL` | `https://ordos.localhost:8444` | ordos's `api-url`: the interface, the issuer of job tokens, the audience of the board's webhooks. |
| `BOARD_URL` | `https://board.localhost:8443` | The board's `api-url`: the interface, links in comments, the issuer of the board's tokens. |
| `GIT_URL` | `http://git.localhost:3000` | Gitea's `ROOT_URL`: links to branches and pull requests. |
| `APP_URL` | `http://rooms.localhost:8080` | Links to Rooms. |
| `BIND_ADDRESS` | `127.0.0.1` | The host address the ports are published on. |
| `ORDOS_PORT`, `BOARD_PORT` | `8444`, `8443` | The ports ordos and the board listen on, in their containers and on the host. |
| `IDENTITY_PORT` | `9443` | HTTPS port on `identity.localhost` inside Compose and on the host loopback interface. |
| `GIT_PORT`, `APP_PORT` | `3000`, `8080` | The host ports of Gitea and Rooms. |
| `TLS` | `native` | `native`: ordos and the board serve HTTPS with their own certificate authorities. `proxy`: they serve HTTP behind a reverse proxy. |

Inside the Compose network, `ordos.localhost`, `identity.localhost`, `board.localhost`,
`git.localhost` and `rooms.localhost` are aliases of the services, so the
default addresses work for the servers too. In job containers, curl and git
resolve every `*.localhost` name to the container itself; jobs therefore call
the services by their names (`ordos`, `board`, `gitea`, `rooms`), and the
`*.localhost` addresses only appear in links. With the default TLS mode, keep
the port in `ORDOS_URL` and `BOARD_URL` equal to `ORDOS_PORT` and `BOARD_PORT`.

After changing `.env`, run `docker compose up -d`. A new address replaces the
old one in the configurations, federations, webhooks and variables; links
already written in comments keep the old one.

## Run behind a reverse proxy

To serve the factory on public HTTPS names, put a reverse proxy in front of it
and let the proxy terminate TLS. In `.env`, set the public addresses and
`TLS=proxy`:

```sh
ORDOS_URL=https://ordos.example.com
BOARD_URL=https://board.example.com
GIT_URL=https://git.example.com
APP_URL=https://rooms.example.com
TLS=proxy
```

ordos and the board then serve plain HTTP and have no certificate authority of
their own. Forward each name, at the root path, to the host port:

| Public name | Forward to |
|---|---|
| `ORDOS_URL` | `http://127.0.0.1:8444` (`ORDOS_PORT`) |
| `BOARD_URL` | `http://127.0.0.1:8443` (`BOARD_PORT`) |
| `GIT_URL` | `http://127.0.0.1:3000` (`GIT_PORT`) |
| `APP_URL` | `http://127.0.0.1:8080` (`APP_PORT`) |

With a proxy on another machine, set `BIND_ADDRESS` to an address it reaches,
and keep these ports closed to everybody else.

What the proxy must do:

- Pass the request unchanged: path, query, `Origin` and cookies. ordos and the
  board accept browser writes only from their own origin, and their session
  cookies are `Secure`, so browsers must reach them over HTTPS.
- Accept request bodies of at least 16 MB: definitions, proofs and screenshots
  go through it.

The containers also reach ordos and the board by their public names: the
board fetches ordos's signing keys from `ORDOS_URL` and sends its webhooks
there, ordos fetches the board's keys from `BOARD_URL`, and the setup deploys
through `ORDOS_URL`. The public names must therefore resolve and connect from
inside Docker containers on the server, with certificates the containers trust
(a public certificate authority). Gitea's webhooks and the jobs' calls stay
inside the Compose network.

## Stop and reset

```sh
docker compose stop          # stop; start again with docker compose up -d
docker compose down          # remove the containers, keep the data
docker compose down -v       # remove the containers and all data: intents, runs, repository, database
```

`down -v` also forgets the password and the generated certificate authorities.
The images stay; `docker compose down -v --rmi all` removes them too.

## Troubleshooting

| Symptom | Check |
|---|---|
| `setup` exits with an error | `docker compose logs setup`, fix the cause, then `docker compose up -d` again. |
| `OPENROUTER_API_KEY is empty` or `Set OPENROUTER_API_KEY` | `.env` is in `examples/factory/` and sets the key. |
| A port is already in use | Change `BIND_ADDRESS` or the ports in `.env` (see [Addresses and ports](#addresses-and-ports)). |
| Nothing happens after moving an intent | On the board, as `admin`: **Process → Deliveries**. In ordos: **Received calls** shows each webhook and the triggers it matched. |
| A run failed | Its log in ordos, under **Runs**. An agent error from OpenRouter (credit, unknown model) shows there. |
| Rooms does not show the delivered change | `docker compose logs rooms`: a build that fails keeps the previous version running. |
| A pull request comment starts nothing | The pull request's branch is `intent/rooms-n` or its title starts with `ROOMS-n:`, and the comment is not from `factory`. |
| ordos-board's source is unreachable | Set `ORDOS_BOARD_SOURCE` to a local checkout of ordos-board. |

## How it maps to the ordos documentation

| In the factory | Documentation |
|---|---|
| `init` writes `config.yaml` and `secrets.yaml` | [Configuration](../../docs/configuration.md) |
| Jobs on the Compose network, worker address `https://ordos:8444` | [Network and identity](../../docs/configuration.md#network-and-identity) |
| Board webhooks with `authentication: federation`, the `board` trigger with an `identity` proof | [Connecting ordos-board](../../docs/ordos-board.md), [Incoming federation](../../docs/security.md#incoming-federation) |
| Jobs calling the board with `ordosw identity-token` | [Outgoing job identity](../../docs/security.md#outgoing-job-identity) |
| The `gitea` trigger with an `hmac` proof | [Triggers](../../docs/formats.md#triggers), [Webhook senders](../../docs/security.md#webhook-senders) |
| Secrets and project variables set by the setup | [Named secrets](../../docs/security.md#named-secrets), [Project variables](../../docs/formats.md#project-variables) |
| `ordos deploy definitions --publish` | [Deploy a definitions folder](../../docs/operations.md#deploy-a-definitions-folder) |
| `memory.sh`: knowledge and memory | [Knowledge and memory](../../docs/operations.md#knowledge-and-memory) |
| Element pages: entries and counters | [Element declarations](../../docs/formats.md#element-declarations) |
| `deliver` → `dreaming` | [Transitions and loops](../../docs/workflows.md#transitions-and-loops) |
| `dreaming-batch`: schedule, `memoryElements`, watermark in `workflow/` | [Schedule triggers](../../docs/workflows.md#schedule-triggers), [Resource access](../../docs/formats.md#resource-access-and-job-context), [Consolidating memory](../../docs/knowledge-and-memory.md#consolidating-memory) |

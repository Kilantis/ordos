# ordos

> **In development.** Commands, APIs, configuration and data formats can change without notice.

ordos runs workflows on Kubernetes. An operator request, a webhook or a change
to a watched entry can start a run. Steps launch scripts, builds or AI agents,
and their results determine what happens next.

Declare workflows in YAML or JSON, prepare changes in drafts, then check and
publish them through the CLI, API or built-in web interface. SQLite stores state by
default. Files, archived logs and archived conversations live in an S3 bucket.

## Try it

Follow [Getting started](docs/getting-started.md) to build from source, start a
local server and run your first workflow. The Docker Compose example starts a
local Kubernetes cluster, an image registry and an S3 server.

Then [deploy your first workflows](docs/first-workflows.md). An AI agent can
review pull requests on GitHub or Gitea, review merge requests on GitLab, or
ask follow-up questions about new intents in
[ordos-board](https://github.com/Kilantis/ordos-board).

## Documentation

- [Overview](docs/overview.md) — components and concepts.
- [Write workflows](docs/formats.md) — declarations, with
  [execution behavior](docs/workflows.md) and [CLI operations](docs/operations.md).
- [Run a server](docs/distribution.md) — installation, updates and deployment.
- [Security](docs/security.md) and [current limitations](docs/status.md).
- [Documentation index](docs/README.md) — all guides and references.

## Contribute

Read [Contributing](CONTRIBUTING.md) for the CLA and contribution process, and
[Development](docs/development.md) for builds and tests. Shared interface
components live in [Sienna](https://github.com/Kilantis/sienna).

## License

ordos is source-available under the [Business Source License 1.1](LICENSE).
Production use is permitted for your own purposes or your organization's
internal use; offering or operating it for third parties is not permitted by
the Additional Use Grant. Each version changes to AGPL-3.0-or-later four years
after its first public distribution. See [Licensing](docs/licensing.md).

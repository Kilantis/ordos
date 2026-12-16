# Changelog

Notable changes to this project are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

No version has been released yet.

### Changed

- Memories and knowledge have two scopes, `element` and `project`. Notes a step
  leaves for the next agent belong in element memory.
- A job that declares no memory or knowledge access reads project and element
  memories and project knowledge, and writes element memories. Knowledge writes
  still require a declaration.
- Job access validation refuses `run` and `workflow` for memory and knowledge.
  Access recorded in earlier runs that names them resolves to `element`.
- The run activity `scope` filter accepts `project` or `element` for memories
  and knowledge.
- **Content → Memories** and **Content → Knowledge** filter by project or
  element scope, and the job access editor shows the new defaults.

### Removed

- The `run` and `workflow` scopes of memories and knowledge. Existing entries
  in them are deleted with their history, and the vector indexes are rebuilt.
- The `/runs/{run}/memories`, `/runs/{run}/knowledge`,
  `/workflows/{workflow}/memories` and `/workflows/{workflow}/knowledge`
  routes, and the `runs.memories.*`, `runs.knowledge.*`,
  `workflows.memories.*` and `workflows.knowledge.*` permissions, including
  from custom roles that held them.
- The `--run-id` and `--workflow-id` options of `ordos memories` and
  `ordos knowledge`, and `--scope run|workflow` in these commands and in
  `ordosw memory` and `ordosw knowledge`.

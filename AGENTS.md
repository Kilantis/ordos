# Working on ordos

ordos runs project workflows in containers. The Go module is at the root, with
its code in `cmd/` and `internal/`; `native/` holds the Rust search library,
`ui/` the operator interface, `skills/` and `agents/` the shared skills and
agent roles, `examples/` runnable examples and `docs/` the documentation.
ordos-board is a separate project that connects to ordos through public APIs
only. The [development guide](docs/development.md) covers building, testing and
the API contract.

Follow the user's objective and accepted decisions. Resolve ordinary
implementation choices yourself; ask about missing decisions that materially
change the result. Preserve unrelated work, and make behavior changes explicit
during readability work. Commit, merge or push only when the user asks.

## Guidance

`skills/` holds guidance for Go, software design, APIs, frontend, docs, tests,
development, specification, evidence, review and feedback. Load what helps the
task; they are not cumulative checklists. `agents/` holds portable roles; the
execution environment chooses their model and tools. `CLAUDE.md` links to this
file.

## Conventions

- Applied SQL migrations are immutable: the migration ledger checks their bytes.
  Add a migration for a schema change.
- Tests that open files, sockets or databases use `//go:build integration`.
- Update the generated API types (`ui/src/api/contract.ts`) when their source
  contract changes.
- Documentation and comments describe current behavior. They do not narrate
  history or justify a former state; the changelog and Git history do that.
- Public content is in English and uses synthetic data.
- `tmp/` is ignored and absent from fresh worktrees.

## Checks

`./run.sh ordos test` checks formatting, runs vet and executes the Go tests with
the race detector; `unit` or `integration` selects a level. `./run.sh ui types`
and `./run.sh ui test` check the interface. Runtime probes and smoke scenarios
run separately; see the development guide. Choose the checks for the affected
behavior; prose edits alone do not need the Go suite. Deliver when the requested
behavior and its checks are satisfied, and state what you could not verify.

## Design system

Sienna, the design system shared with ordos-board, has its own repository.
`design-system/` is a committed copy of it: do not edit it here, the CI refuses
it. Change Sienna (by default a checkout in `../sienna`), then run
`./run.sh design-system sync` and commit the copy with the change that uses it.
Follow Sienna's `GUIDELINES.md` for interface work. Application models, API
clients and backend state stay in `ui/`.

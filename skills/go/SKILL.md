---
name: go
description: Write, refactor, or review idiomatic Go code, including names, APIs, errors, concurrency, and Go test mechanics. Complements general test-design guidance without prescribing coverage.
---

# Go

Use ordinary Go that another Go developer can read without learning a local
dialect. These are decision aids, not grounds for unrelated rewrites. Check the
module's `go` directive before relying on newer language or library features;
use `gofmt` rather than hand-maintaining formatting.

## Names and comments

Read names at the call site, including the package qualifier. Prefer short,
specific package names and avoid repetition such as `store.StoreClient` when a
simpler name explains the role. Use mixed caps and familiar initialisms: `runID`,
`URL`, `HTTPClient`.

Short locals such as `i`, `n`, `err` and `ok` suit small scopes. Use role names
such as `attempt` or `receipt` when more context is needed; length alone does not
make a name clearer. Keep receiver names consistent across a type's methods.

Operations commonly use verbs; accessors and predicates can naturally be
`Deadline()`, `Name()` or `Ready()`. `Get` and `List` can clarify repository
lookups. Neither a universal verb rule nor a mandatory interface suffix helps.
Prefer familiar capability names such as `Reader` when they fit the contract.

Doc comments identify the declaration and explain useful caller expectations.
Other comments explain decisions, ownership or surprising failure behavior.
Use direct sentences, without restating the code or shortening away necessary
rationale. Explain a limit's purpose without inventing a basis for its exact value.

See [Effective Go: names](https://go.dev/doc/effective_go#names).

## APIs and errors

Let concrete usage justify abstractions. Small interfaces generally belong with
their consumers. A test double can help reveal a useful boundary, but does not
by itself justify an interface around every concrete type.
Use generics when shared type-safe behavior is clearer than the alternatives,
not to build a framework around one use case.

Return enough error context to identify the failed operation without exposing
secrets. Use `%w` when callers should retain access to the cause, and `errors.Is`
or `errors.As` for wrapped errors. Wrapping exposes a dependency to callers, so
consider the API boundary. Prefer explicit errors for expected failures;
handle or report them at the layer responsible for the outcome.

Choose receivers according to mutation and ownership. Avoid copying values with
mutexes or other state that must not be copied after use. A typed nil pointer
inside an interface is not a nil interface; return a plain `nil` error on success.
Slices and maps may share backing state: copy when ownership requires it, and
preserve meaningful nil/empty distinctions at serialization boundaries.

References: [review comments](https://go.dev/wiki/CodeReviewComments),
[error wrapping](https://go.dev/blog/go1.13-errors),
[nil errors](https://go.dev/doc/faq#nil_error).

## Lifetimes and concurrency

Pass request contexts explicitly, conventionally first as `ctx`; propagate
cancellation and call the cancel function for contexts you create. Avoid hiding
configuration in context values. A cancellation signal does not wait for work
to finish: make goroutine ownership, stopping and completion clear.

Use concurrency where it serves the task. Choose synchronization for the shared
state or communication involved; channels do not automatically remove races.
Acquire resources with a clear cleanup owner. A `defer` inside a long loop runs
at function exit, so scope cleanup when resources should be released per iteration.

For modules using Go 1.22 or later, variables declared by a loop are per-iteration;
do not add obsolete `item := item` copies mechanically. Variables assigned from
outside the loop and shared referenced data still require care.

References: [context](https://pkg.go.dev/context),
[loop variable semantics](https://go.dev/blog/loopvar-preview).

## Go test mechanics

Use readable `TestXxx` names and subtests when they improve failure diagnosis.
Mark helpers with `t.Helper()`, use `t.TempDir()` and `t.Cleanup()` for owned test
resources, and keep useful `got`/`want` diagnostics near assertions. Select
external or same-package tests according to what the test needs to observe.

Use `t.Parallel()` only with independent state. `t.Setenv()` and `t.Chdir()` change
process-wide state and cannot be used in tests with parallel execution or parallel
ancestors. Send goroutine failures back to the test goroutine before calling
`t.Fatal`; it does not terminate other goroutines.

Run the relevant tests and `go vet` under the project's build tags. Use `-race`
for exercised concurrency; it is not proof of race freedom. Bound exploratory
fuzzing with `-fuzztime`. Use benchmarks to answer a performance question, not
as a mandatory phase. Coverage selection and contract scope belong to general
test-design guidance, not a Go-specific completeness requirement.

References: [testing](https://pkg.go.dev/testing),
[fuzzing](https://go.dev/doc/tutorial/fuzz).

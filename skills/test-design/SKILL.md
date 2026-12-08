---
name: test-design
description: Choose useful coverage for changed behavior, design focused unit or integration tests, and define interface contract or end-to-end scenarios. Use for test design and misleading or flaky coverage, not routine deterministic test debugging.
---

# Test design

Start with the behavior at risk and the mistake a test should detect. A function,
branch or interface does not automatically need a new test. Use existing coverage
when it already establishes the property; readability edits rarely add behavior.

## Choose the scope

| Purpose | Approach |
|---|---|
| A local decision with controlled inputs or collaborator responses | [Unit test](references/unit.md) |
| One adapter's persistence or protocol behavior | [Integration test](references/integration.md) |
| A specific behavioral guarantee callers need from interchangeable implementations | [Shared contract](references/contract.md) |
| A user outcome that needs the complete product | [Scenario](references/scenario.md) |

Choose the least expensive scope that establishes the claim. A shared contract
is a purpose, not a test level. Follow the project's resource and test-placement
conventions; language-specific mechanics belong in its language guidance.

## Make the test meaningful

Keep the action and expected result visible. Use independent expected values and
fixtures that distinguish the intended behavior from plausible mistakes. Confirm
that setup reaches the condition being tested: an unrelated error must not count
as the expected refusal or cancellation.

Use real cheap collaborators and small fakes for controlled boundary responses.
Do not replace the implementation whose behavior is being tested. Isolate mutable
resources, clean up after failure, and synchronize observable events instead of
using sleeps as evidence of ordering. Add failure timeouts so a defect cannot
leave the test hanging.

## Bound the investigation

Select cases for distinct meaningful outcomes, not every combination of inputs,
roles or schedules. An interface contract covers the guarantees callers actually
depend on, not all possible uses of the implementation. A reviewer proposing a
case should identify the requirement and concrete consequence it protects.

Mutation testing is optional evidence for a specific doubt, not a required phase.
If useful, choose the hypothesis and a bounded experiment before starting, then
restore the implementation. A surviving mutant may be equivalent, outside the
contract or a useful gap; investigate that distinction rather than chasing a score.
Do not expand tests or run adversarial review cycles merely to eliminate survivors.

Finish when the relevant behavior is covered and checks pass. Reopen a case for
new evidence, not a reformulation of the same hypothetical concern. If a required
property cannot be exercised through the chosen boundary, use a suitable lower
level or report the verification limit. Do not invent stronger guarantees or add
production mechanisms just to satisfy the test.

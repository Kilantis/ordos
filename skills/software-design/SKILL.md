---
name: software-design
description: Reason about component responsibilities, validation ownership, and behavioral boundaries when a design change could belong in several places. Use for concrete boundary decisions, not routine local edits.
---

# Component design

Start with the behavior being changed and the components involved. Choose a
coherent boundary that limits dependencies and makes changes easier to understand.
Small size alone is not a design goal. Existing architecture is useful context,
not a reason to add layers automatically.

A domain boundary groups concepts, vocabulary and rules that belong together.
Consider what must stay consistent and what changes for the same reasons. The
same term can have different meanings in different domains; translate where
needed rather than forcing a shared model. A domain need not correspond to one
package, service or deployment, and each business concept does not need its own
component.

## Assign responsibilities

Place a rule with the component that owns its meaning and can enforce it. The
entry point may need an early resource bound before decoding or allocating; the
domain component may enforce a different semantic limit. Distinguish those
purposes instead of treating every check as duplication or repeating one policy
throughout the stack.

For example, a transport can bound request bytes, a domain can validate an
artifact key, and storage can validate the complete address it constructs.
Their representations and risks differ. State the minimum capability a caller
needs from the next component when compatibility depends on it.

Keep parsing and domain decisions separate when that makes the boundary clearer.
A file adapter can translate external syntax into domain objects, while the
component owns their semantic validation. This does not prohibit a parsing or
storage library from reading files when that is its actual purpose.

Validate for the operation being requested. A draft can be valid to save without
being ready to execute; avoid a universal validity rule when the domain has
different requirements for those actions.

Use another component's public contract without depending on its internal
representation or reinterpreting rules it owns. The composition layer may inspect
declared fields to connect components and check their compatibility. Avoid
independent copies of the same policy that can drift.

## State practical contracts

Describe the outcome callers rely on under named conditions. For example, two
claimants cannot both obtain the same job. Avoid prescriptions about tables,
locks or algorithms unless the mechanism itself is a requirement.

Scope failure promises carefully: identify the operation, state and failure mode
before claiming atomicity, durability or cancellation. Process crashes, transport
timeouts and power loss are different conditions. Do not strengthen a contract
beyond what callers need or implementations can provide.

When a boundary is unclear, compare concrete alternatives by caller impact,
ownership and implementation cost. Make an ordinary local choice when the task
permits it; surface a missing product decision when it changes behavior. Finish
with a workable decision and its relevant tradeoff, not an exhaustive architecture
exercise. Contract-test design is a separate task when coverage is needed.

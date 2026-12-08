# Interface contract tests

A shared contract suite checks the behavioral guarantees that callers need from
interchangeable implementations beyond their type signatures. It is not a full
conformance matrix for everything an interface could conceivably do.

## Find the actual guarantee

Read the relevant caller and interface contract. Identify an operation, the
conditions under which it is used, and the observable result the caller relies
on. For example, two workers claiming one job must not both receive it. That
specific exclusion deserves shared coverage; it does not require testing every
method under every role and state.

Express the requirement as an outcome, not a mechanism. "A rejected claim leaves
the assignment unchanged" can be tested across adapters; "use a unique SQL
index" is an implementation choice. Do not turn a broad comment such as "atomic"
into guarantees about unrelated operations or failure modes.

If the expected behavior is ambiguous or impossible under the stated failure
model, resolve or report that contract issue. Do not make a fake promise more
than real implementations can provide or silently weaken an established promise.

## Exercise it through the boundary

Use a shared suite with a constructor for each supported implementation when
that avoids duplicating the same behavioral cases. The constructor supplies real
resources at the level the adapter needs. Assert through the interface without
inspecting private tables or substituting a fake for the adapter under test.

Pick the cases needed to distinguish plausible violations of the named guarantee.
Vary a key component or operation order when it changes that guarantee; do not
generate their Cartesian product by default. Keep expected values independent
from mutable inputs.

Concurrent cases need controlled coordination and a bounded failure timeout.
Repetition may help expose a race, but it does not prove every schedule. If the
boundary cannot expose an intermediate state reliably, use adapter-specific
instrumentation or tests where appropriate and state the remaining limitation.
Crash and power-loss claims need a setup capable of reproducing those failures;
ordinary read-after-write tests do not establish them.

## Keep the scope useful

Put adapter-specific SQL and protocol checks beside that adapter. Expand the
shared suite for a caller dependency or an explicit contract requirement.
The parent skill covers bounded mutation experiments and review; missing shared
coverage alone does not prove an implementation defect.

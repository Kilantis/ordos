---
name: development
description: Implement a requested software change with proportionate planning and verification. Use for implementation work spanning several concerns, not as a mandatory process for every edit.
---

# Development

Start from the requested behavior and decisions already made. Read enough of the
callers and affected implementation to choose a coherent change. Existing patterns
are context, not instructions to repeat a demonstrated defect.

Use a plan when dependencies or uncertainty make it useful. Do routine local work
directly. Choose layers, options and abstractions for the current requirements and likely
changes supported by the project context. Keep their cost proportionate.

Verify the behavior at a suitable boundary. A failing check is useful only when
it exercises the operation and distinguishes the expected result. Update public
contracts, examples and documentation affected by the change.

Report the result, meaningful behavior changes and verification limits. Stop when
the requested outcome and relevant checks are satisfied; a newly imagined edge
case is not automatically another requirement.

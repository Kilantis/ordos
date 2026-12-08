# Unit tests

Use unit tests for local decisions whose inputs and collaborator outcomes can be
controlled directly. Follow the project's definition of the unit boundary.

Choose cases for meaningful alternatives: a relevant accepted and rejected value,
a boundary that changes the result, or competing choices in a selection. These
are examples, not a checklist to apply to every function.

Use real collaborators when cheap and deterministic. Small fakes are useful when
a caller must react to a particular boundary result. Avoid mocking internal
functions merely to preserve the current code arrangement.

Table-driven cases help when setup and assertions have the same shape. Separate
cases needing substantially different verification. Calculate expected values
independently from the production algorithm and avoid aliases to mutable inputs.

Helpers can prepare fixtures and reduce repetitive setup while leaving the
important comparisons visible. A forwarding function or simple getter needs no
special test unless there is a meaningful behavior at risk.

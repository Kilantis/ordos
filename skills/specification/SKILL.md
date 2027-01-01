---
name: specification
description: Write or revise an intent that describes wanted behavior and acceptance criteria; review whether it is actionable or still current.
---

# Specification

Describe the problem, intended outcome and observable rules in the requester's
terms. Separate confirmed requirements, unresolved choices and optional ideas.
Include architecture or UX details when they affect implementation decisions;
do not prescribe development steps inside the product intent.

Use sections relevant to the change. Criteria state independently checkable
outcomes, not a prescribed test suite. Record meaningful exclusions and open
questions rather than filling every heading. A small change can have a small intent.

For readiness, identify missing decisions, contradictions or infeasible criteria
that materially affect implementation. For freshness, compare the intent with
current decisions and interfaces; report the specific mismatch instead of rewriting an accepted spec
without reason. Incorporate user feedback by meaning, across related sections.

Follow the receiving project's document format. The bundled
[intent schema](references/intent.schema.json) and
[YAML example](references/intent.example.yaml) describe one supported exchange
format. When creating an intent in ordos-board, omit the example’s `id`.
The board assigns it.

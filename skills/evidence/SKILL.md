---
name: evidence
description: Record and present understandable proof of a software change through ordered scenarios and relevant contract changes.
---

# Evidence

Help a reader understand what changed and what was actually observed. Record
concrete actions and results, with enough context to interpret them. Do not invent
successful executions or substitute a model definition for an observed response.

Choose sections that help explain the work. Keep scenario steps chronological
and distinguish contract changes from observed results. Follow the receiving
project's format. The bundled [proof schema](references/proof.schema.json) and
[YAML example](references/proof.example.yaml) describe one supported exchange
format: scenarios are grouped by entry channel, even when later steps cross
other surfaces. Use this structure when the receiving system expects it.

For API calls, preserve actual query values, useful headers, bodies and the
applicable request/response models. For CLI calls, preserve command, output streams
and exit status. For SQL, preserve query, relevant parameters and typed rows.
Describe schema additions, removals and modifications with useful before/after
structure. Unknown kinds retain their structured data.

An expected refusal may pass its check. Record failures, skipped or interrupted
work explicitly. Capture images or video when they explain an interaction; keep
the URL, pointer and clicks visible without obscuring the result. Reference media
files rather than embedding their bytes. Remove actual secrets from evidence.

Where useful, produce recordings from maintained scenario tests, so behavior and
proof evolve together. Recording does not replace assertions. A separate demo
can serve a different audience; avoid maintaining the same scenario twice
without a useful distinction. Choose proof appropriate to the claim.

---
name: api
description: Design or review public APIs, their representations, errors, permissions and collection behavior across transports.
---

# API

Describe the operations callers need and who owns their rules. Keep transport
representations separate where they differ from domain or persistence types;
avoid copies with no purpose. Name resources and operations with domain terms
that callers already use.

Make authorization apply to the addressed resource and operation. Bound expensive
input before allocating resources. Distinguish malformed input, missing resources,
conflicts and internal failure without exposing secrets.

For large collections, filter, order and paginate on the server. Choose cursor or
offset pagination for the actual navigation and consistency needs. Cursor order
needs a stable tie-breaker; bind continuation to the applicable query. Do not
simulate a paginated collection by loading everything in the client.

Make partial updates, replacement, retries and concurrent edits explicit when they
matter. Maintain one authoritative contract, whether defined in code or a schema,
and use the project's generation workflow when available. Check representative
request/response examples, including meaningful refusals. A schema and a runtime
validator should not describe different rules for the same value.

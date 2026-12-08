# Integration tests

Integration tests exercise one implementation against its real filesystem,
database, or protocol, without requiring the entire product.

They establish properties such as valid SQL, persisted data shape, supported
migration paths, and client/server protocol compatibility. Follow the project's
conventions for organizing and selecting tests.

Share cases for specific caller-required guarantees across interchangeable
adapters when useful; a [contract suite](contract.md) can run at integration
level. A specific SQL query's column mapping belongs beside that database adapter.

## Dependencies

Use real compatible infrastructure when testing owned state semantics: databases,
filesystems, object stores, caches, and queues. An ephemeral compatible service is
appropriate even if production uses a hosted service.

For an external product such as a payment provider, forge, or identity service,
a local protocol server suits repeatable mapping tests. Use the real service
when its behavior is the subject of verification, with isolated data and an
explicit way to run those checks. Account for availability and rate limits.

Choose based on the claim: persistence semantics require the implementation;
request and response mapping can use a controlled protocol peer.

## Verification

Observe resulting state rather than incidental call order or counts. Calls matter
when they are the contract, such as serving a cached result without another read.
Synchronize concurrent operations explicitly instead of using sleeps as evidence
of exclusion or ordering.

Avoid repeating unit-level parsing cases through a full server or replacing the
infrastructure whose behavior the test is intended to establish.

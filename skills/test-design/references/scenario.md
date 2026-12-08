# Scenario tests

A scenario verifies a user outcome with the running product and its dependencies.
Use this scope for behavior that needs the complete workflow, such as receiving
an event, executing work and letting an operator read the result.

Act and observe through the product interfaces available to each actor. If a
necessary observation requires storage access, identify it as an internal check
rather than a user-facing capability. Do not add a product interface
solely to make a test convenient.

Keep the scenario focused on its outcome. Additional flag mappings, parsing
refusals and isolated boundary cases usually belong in cheaper tests. Avoid
repeating the same story for every interface or grouping unrelated checks merely
to share the environment.

Use isolated resources and bounded waits for observable progress. Keep incidental
data local to the scenario. Explain non-obvious setup and provide diagnostics
that distinguish setup failure from a failed product outcome. A walkthrough or
recording can help explain the result or support review; it is not required for
every scenario.

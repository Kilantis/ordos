---
name: frontend
description: Build or review interactive interfaces, state ownership, API integration, accessibility and user-visible failure handling.
---

# Frontend

Start with the user's task and the states needed to complete it: loading, empty,
ready, editing and failure where applicable. Use ordinary product terms. Preserve
keyboard navigation, labels and focus through updates.

Identify the authority for shared data and the state needed for local editing,
optimistic updates or offline work. Make save and publish behavior clear. Model
distinct editing modes without keeping redundant state that can disagree. Client
validation can guide input; server-owned rules still need server enforcement.

Ask the server to filter and paginate large collections. Fetch according to visible
need and account for browser memory when processing files or large datasets.
Split code or components for a concrete loading or responsibility problem, not a line-count goal.

Show actionable failures and retain enough diagnostic context for debugging without
logging secrets. Test consequential interactions, routing and API integration;
rendering a mock alone does not establish that the real workflow works.

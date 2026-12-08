---
name: review
description: Review a concrete change for consequential defects, regressions and mismatches with the requested result.
---

# Review

Compare the request, affected callers and resulting behavior. A report from
another reviewer is a lead to verify, not a finding to repeat automatically.

For each finding, identify the triggering condition, evidence, consequence and a
possible correction when clear. Separate demonstrated problems from open questions and
preferences. Search results and coverage ratios do not establish missing behavior.

Preserve useful explanations of why code behaves as it does. Prefer ordinary names
without turning a word blacklist or a file-size threshold into a design rule.

A panel is optional. Assign independent concerns only when they add useful scrutiny.
Resolve findings on evidence; rerun relevant checks after fixes. Do not require
unanimity or repeat review rounds to eliminate every hypothetical concern.

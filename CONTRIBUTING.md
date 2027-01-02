# Contributing to ordos

ordos is source-available under the [BSL 1.1](LICENSE). Read the
[licensing guide](docs/licensing.md) before reusing or distributing its code.
Submit only material you are entitled to contribute and retain third-party
license and attribution notices.

Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md). Report
security problems privately, as [SECURITY.md](SECURITY.md) explains.

## Sign the Contributor License Agreement

A pull request can be merged only after each of its authors is covered by the
[Contributor License Agreement](CLA.md). Sign it once at
[cla.kilantis.com](https://cla.kilantis.com) with your GitHub account: the
signature covers your present and future contributions. The CLA check on your
pull request says when one is missing. Authors are identified by the GitHub
accounts linked to their commits' e-mail addresses.

If you contribute as part of your job, your employer may own your work. Have
your employer sign the
[Corporate Contributor License Agreement](CLA-corporate.md) listing your GitHub
account, or make sure you have its permission, before contributing.

## Prepare a change

Read the [development guide](docs/development.md) and
the conventions relevant to your change. The Go module is at the root; the
operator interface is in `ui/`. The separate ordos-board project integrates
through public APIs. Shared presentation components belong to
[Sienna](https://github.com/Kilantis/sienna): `design-system/` is a copy of it, so
propose changes to those files in Sienna. Application models and API clients
stay in `ui/`.

For a bug, describe the triggering input, expected result and observed behavior.
For a behavior or API change, explain who uses it and how existing callers or
stored data are affected. Keep unrelated changes separate.

Never include credentials, private installation data, customer material or
generated build bundles. Examples must work with disposable values. Write new
or updated documentation in English and update it when behavior changes.

## Validate and submit

Use the checks appropriate to the behavior, as described in
[Development](docs/development.md). Add a regression test that exercises each
fixed bug. For Go changes, the normal check is:

```sh
./run.sh ordos test
```

Interface changes also need relevant TypeScript, unit and browser checks.
Regenerate API types when the Go contract changes. Preserve applied SQL
migrations byte-for-byte and add a new migration for a schema change.

In the pull request, state the problem, resulting behavior, checks actually run
and any remaining verification limits. A test that could not start because of
missing infrastructure is not a passed check. Include screenshots when they help
review a visible interface change, using synthetic data.

The CLA policy applies to every pull request, including drafts. Automated
enforcement requires external service and branch-protection configuration; see
[CI](docs/ci.md#contributor-license-agreement). CI runs on
non-draft pull requests targeting `main`. Mark the request ready for review when
the change and its explanation are ready. Release tags publish
artifacts; creating a pull request does not authorize a release or deployment.

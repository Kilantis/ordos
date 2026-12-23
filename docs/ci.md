# Continuous integration

[CI](../.github/workflows/ci.yaml) runs on pushes to `main`, non-draft pull
requests targeting `main` and manual dispatch from GitHub Actions. Marking a pull request ready
for review starts its checks; returning it to draft cancels an ongoing run and
skips new checks. Checks use fresh Ubuntu 24.04 VMs; the macOS build uses a macOS 15 VM. A newer run on the same
branch cancels the previous one.

## Checks

| Job | What it runs |
| --- | --- |
| Build and packaging scripts | Unit tests of the build and packaging tools, and the design system copy check. |
| Go | The ordos script: formatting, vet, unit and integration tests with the race detector. |
| Frontend | TypeScript and unit tests. |
| Live API | Pages against a real server executing Docker jobs and regeneration of the OpenAPI client contract. A changed contract fails the check. |
| Runtime / docker and kubernetes | Real driver probes and the full smoke scenarios with both disk and MinIO S3 storage. |
| Production binaries / Linux amd64, Linux arm64, macOS arm64 | Build ordos in development and production modes, run ordos’s native search tests, test the embedded UI in Chromium on Linux amd64, verify a clean source tree, and archive the production binaries. |

The workflow uses the commands documented in [development](development.md).
It does not set a coverage-score target. Opt-in blob store crash campaigns remain
separate from ordinary CI.

## Runtimes

Docker runs directly on the hosted VM. Kubernetes runs inside Docker using k3d;
`tools/kube.sh` creates and removes a disposable cluster. The cluster is shared
by the Kubernetes probes and smoke scenarios within that job only. Jobs reach
the test server through the Docker network gateway, not host loopback.

Go comes from each module's `go.mod`; Node uses the 22 release line. npm installs
from lockfiles. Chromium is installed through the locked Playwright dependency.
k3d and kubectl are pinned to compatible versions and downloads are checked.
BusyBox and MinIO use the image tags already chosen by the runtime tests.
Public registries must be reachable; these are real integration checks.

## Outputs and access

Successful builds upload artifacts per platform, with commit-based versions in
archive names: an `ordosd` server archive with CLI, workers, models and examples,
plus a CLI-only `ordos` archive.

Tar preserves executable permissions. `ordosd` embeds its UI; workers and model/runtime files are
shipped alongside the binary. CI archives are retained
for seven days. No generated bundle is committed.

`design-system/` is a copy of [Sienna](https://github.com/Kilantis/sienna), the
design system. `./run.sh design-system check` fails when its files differ from
the copy recorded in `design-system/SOURCE`, so a change to them must come from
Sienna. Sienna's own checks run in its repository.

ordos production builds use the pinned Bookworm builder in `tools/build.Dockerfile`
on Linux and Rust 1.100.1 on macOS. Cargo sources, native build outputs and model
downloads are cached by their pinned inputs. Native integration tests execute on Linux amd64, Linux arm64 and macOS arm64.

## Contributor License Agreement

Project policy requires every pull request author to sign [CLA.md](../CLA.md),
including on drafts. The CLA service reports a status check on each pull
request and links to the signing page when a signature is missing. Branch
protection on `main` requires that check.

Companies sign the [corporate agreement](../CLA-corporate.md) outside GitHub;
their employees still sign the individual agreement with their own accounts.

## Releases

Push a version tag to build and publish a version:

```sh
git tag v1.2.0
git push origin v1.2.0
```

[Release](../.github/workflows/release.yaml) first runs CI at the tagged commit. Once it passes, native runners build and execute the
version command on Linux amd64 (x86_64), Linux arm64 and macOS arm64. The numeric
version from the tag is embedded in each binary, including all three ordos workers.

For `v1.2.0`, the release contains:

```text
ordosd-1.2.0-linux-amd64.tar.gz
ordos-1.2.0-linux-amd64.tar.gz
ordosd-1.2.0-linux-arm64.tar.gz
ordos-1.2.0-linux-arm64.tar.gz
ordosd-1.2.0-darwin-arm64.tar.gz
ordos-1.2.0-darwin-arm64.tar.gz
SHA256SUMS
```

Server archives include the `ordosd` and `ordos` binaries, the workers for all
three platforms, the embedding model and native runtime under `models/`,
`LICENSE`, `THIRD_PARTY_NOTICES.txt`, the [distribution guide](distribution.md)
as `README.md`, and configuration, Docker and Helm examples. CLI archives contain
the `ordos` binary, `LICENSE`, its dependency notices and a short `README.md`;
model and runtime notices remain with the server models.
The examples contain no production credentials. Configuration and data remain
external to the binaries. macOS binaries are not Developer ID signed or notarized.

All six archives must succeed before publication. Uploads are assembled in a
draft release, then published together; an existing published release is never
overwritten. A version such as `1.2.0-rc.1` creates a prerelease; any other version becomes
the repository's latest release. No deployment is performed.

To verify packaging without creating a tag or release, launch **Release** manually
with a version such as `0.0.0-ci`. It runs the same checks and
native builds, retains the archives as Actions artifacts, and skips publication.

The test and build jobs need no production credentials and grant their GitHub
token only read access to repository contents. Only the release publication job
has `contents: write`. Checkouts do not retain the token in Git configuration.
Actions are pinned by commit; Dependabot proposes monthly updates.

GitHub Actions must be enabled for the repository. If branch protection is
added, select the checks from a completed run; a workflow file alone does not
prevent merging a failing branch.

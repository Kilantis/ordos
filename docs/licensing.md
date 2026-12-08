# Licensing

ordos is **source-available** under the [Business Source License 1.1](../LICENSE)
(BSL), not open source. This page summarizes that license; the
[license text](../LICENSE) governs.

## What the license covers

The Licensed Work is ordos, including its first-party source code, binaries,
interfaces, documentation, scripts, examples, skills, agent roles and resources
in this repository. Three exceptions apply:

- Third-party materials, such as dependencies, fonts, models and native
  runtimes, keep their own licenses.
- The design system embedded in the interface comes from its own repository
  and is licensed under the Apache License, Version 2.0.
- Files in any directory named `ee` are not part of the Licensed Work. They are
  licensed separately under the terms stated in that directory.

The license grants no right to Kilantis trademarks or logos.

## Permitted use

Anyone may copy, modify, create derivative works, redistribute and make
non-production use of the Licensed Work.

The Additional Use Grant permits production use:

| Use | Under the Additional Use Grant |
|---|---|
| Run ordos for your own purposes or your organization's internal use | Permitted |
| Offer ordos to third parties as a hosted service, SaaS or platform | Not permitted |
| Install, configure, maintain, operate or manage ordos instances for or on behalf of third parties, for a fee or not, in their infrastructure or yours | Not permitted |

Production use outside the grant requires a commercial license from Kilantis;
otherwise it must stop. Contact Kilantis for other licensing arrangements.

## Redistribution and modifications

Every original or modified copy, and every derivative work, is subject to the
BSL and must display it conspicuously.

As a condition of production use under the Additional Use Grant, if you
distribute a modified version to third parties, you must make its source code
available to those recipients under the BSL, with a notice identifying ordos as
the original work. This condition applies only to the Additional Use Grant; it
does not restrict the rights to copy, modify, create derivative works,
redistribute or make non-production use.

Using the Licensed Work in violation of the license terminates your rights for
the current and all other versions.

## Change to AGPL

Each version changes to the GNU Affero General Public License 3.0 or later four
years after that version is first publicly distributed under the BSL. Each
version has its own change date.

## Third-party notices

Release archives include the ordos `LICENSE` and a `THIRD_PARTY_NOTICES.txt` for
their Go dependencies and, in the server archive, the embedded design system,
interface and font packages. The server's `models/` directory carries the model, ONNX Runtime
and Rust dependency licenses and notices. Keep these files with the binaries when
redistributing them. The supplied Docker image keeps the license and notices
under `/opt/ordos/`, with the model and runtime notices under
`/opt/ordos/models/`.

# Abakuc Pulumi provider

Specification-led native Go provider candidate. **The Project implementation is
experimental; no released or fully acceptance-qualified provider is available.** The initial
discovery report is historical; later bounded qualification is recorded in proofs/.
Deployed public API and provider-compatible authority acceptance remain outstanding.
Current implementation and qualification evidence are summarised in
`docs/progress-2026-12-06.txt` and `proofs/native-project-qualification.json`.

Start with `docs/discovery.txt`, `docs/architecture/0001-native-provider.txt`,
`docs/backlog.txt`, and `specs/requirements.txt`. Finite candidate models are in
`specs/`; their manifests and verification limits are in `proofs/`.
`engineering/session.json` uses the existing Vinculum workflow format.

`provider/` implements the official inferred SDK adapter and authenticated public
Project client. Its pure operation-key component implements `specs/operation-keys.txt`.
Read `specs/project-provider.txt` and `docs/architecture/0003-native-sdk.txt` for the
concrete contract, SDK decisions and verification limits. Tests do not establish live
identity activation or end-to-end idempotency across every required failure mode.

This repository contains provider-specific material only. Abakuc retains control
plane authority; customer stacks and state remain customer-owned. Infrastructure
recovery must use the independent foundation stacks, not this provider.

## AWS organisation module

[`aws/`](aws/README.md) is a separate Go module, independent of the provider above. It
manages an AWS organisation: accounts, sign-in access, a deploy role for one GitHub
workflow, and an audit trail. It is unreleased.

Status: experimental provider candidate, not release-ready. Licensed under MIT;
see LICENSE. Licence approval does not imply production qualification.

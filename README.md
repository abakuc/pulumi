# Abakuc Pulumi provider

Specification-led foundation for the proposed native Go provider. **No managed
resources, generated SDKs or released provider are available yet.** Project CRUD
and provider-compatible deployment authority are missing from the public contract.

Start with `docs/discovery.txt`, `docs/architecture/0001-native-provider.txt`,
`docs/backlog.txt`, and `specs/requirements.txt`. Finite candidate models are in
`specs/`; their manifests and verification limits are in `proofs/`.
`engineering/session.json` uses the existing Vinculum workflow format.

This repository contains provider-specific material only. Abakuc retains control
plane authority; customer stacks and state remain customer-owned. Infrastructure
recovery must use the independent foundation stacks, not this provider.

Status: discovery/specification candidate, not release-ready. Apache 2.0 is proposed
but not yet approved. Do not distribute as licensed production software.

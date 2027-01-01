# Abakuc Pulumi provider: agent notes

These notes are for agents and contributors working in this repository. Abakuc maintainers also follow the shared Abakuc agent rules and glossary, which are kept in a private repository. The rules that matter for this public repository are repeated below.

## This repository

This is a specification-led native Go provider candidate. The Project implementation is experimental. No released or fully acceptance-qualified provider exists, and the deployed public API and authority acceptance are still outstanding.

Read the README, `docs/discovery.txt`, the owning `specs/` files and `proofs/README.md` first.

## Commands

- `make test`: race-enabled Go tests and vet for `provider/` and `engineering/`.
- `make build`, `make schema` and `make sdk`.
- `make test-aws`: tests and vet for the separate `aws/` module. Its Floci test runs in CI.

## Rules

- Follow the pinned abakuc/docs development procedure and GitHub lifecycle. Shared pins belong in `contracts.lock.json`.
- Use Vinculum for execution, Holodeck for qualification and Holomatrix for disposable environments. Don't add an execution engine, and don't call private platform stores from this provider.
- Keep requirements, finite inputs, negative controls and implementation conformance together. A parser pass is not a proof, and a mock lifecycle is not acceptance.
- Keep failed evidence outside source control. Don't release without exact-candidate approval, complete lifecycle evidence, and approval of the public contract and licence.
- Runtime ownership: Rust for shared platform decisions, Go for provider and host integration, and existing TypeScript for Workers and Durable Objects. Add no new Python. Never rewrite a protected evaluator just to remove its language dependency.
- Never weaken a gate to make a change pass. Planned tests and proposed approvals are not evidence.
- Don't add AI-assistant attribution trailers or footers to commits or pull requests.

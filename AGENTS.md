# Provider development
Read README.md, docs/discovery.txt, owning specs/ files and proofs/README.md first.
Follow the pinned abakuc/docs development and GitHub lifecycle. Use Vinculum for
execution, Holodeck for qualification, Holomatrix for disposable environments.
Do not add an execution engine or call private platform stores from this provider.
Keep requirements, finite inputs, negative controls and implementation conformance
together. A parser pass is not a Bend proof. A mock lifecycle is not acceptance.
Preserve failed evidence outside source control. No release without exact-candidate
approval, completed lifecycle evidence, public contract and licence approval.

Runtime ownership: Rust for shared platform decisions, Go for provider and host
integration, existing TypeScript for Workers/Durable Objects. Use existing Python
verification tooling only where still required; add no new Python scripts/modules.
Never rewrite a protected evaluator merely to remove its current language dependency.

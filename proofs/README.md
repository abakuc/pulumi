# Verification status

Candidate finite contracts only. Use the pinned `abakuc/docs/proofs/portable` gate;
no new Bend runtime or checker is included. Allium files and initial valuations
live in `specs/`, with `manifest.candidate.json` here. Full generated MODEL.bend,
PROOF.bend, REFERENCE.bend, counterexamples and tool digests stay outside Git.

The observation model establishes only finite stuttering for preview/import/refresh.
It does not model HTTP or secret flows. Admission models establish only conjunctions
of externally supplied facts; authentication, revisions, crypto, finance, async
completion and production implementation remain separate obligations.

Full qualification requires pinned Linux ARM64 tools and BendTT kernel. A local
Allium/independent-enumeration pass on x86-64 is not MODEL_CHECKED or FORMALLY_PROVEN.
Adding this repository to the shared gate is an explicit evaluator registration
change; do not disguise it as a customer or weaken the repository allowlist.

Lean decision: no additional theorem needed for these finite guard/stutter models.
General delegation composition, arbitrary DAG properties and financial refinement
will need deductive treatment when those contracts exist. A general Lean primitive
was not confirmed; the existing Lean-built BendTT kernel is a separate use of Lean.

No provider implementation, conformance suite, live acceptance, release approval or
universal idempotency proof exists at this stage. See evidence-status.json.

Observation candidate revision: Preview, Import and Refresh now carry an explicit
readOnly admission fact and matching required_yes/guard-removal controls. This lets
the existing full checker exercise each event's denial, rather than admitting a
manifest with no negative controls. readOnly is an adapter obligation, not proof
that a real HTTP call has no effects. The stutter requirement is unchanged. The
previous local effectful-preview diagnostic remains retained as historical evidence.
The six admission candidates instantiate the same abstraction; only shared provider
admission and observation are proposed for initial protected registration, not six
independent full resource proofs. Domain lifecycle models remain separate.

Current bounded model evidence: provider-model-check-2026-12-05.json records the
successful protected run 47504241867 at public source a3c6499. Admission and
observation contributed 24 obligations, 152 rows and six detected negative controls.
The earlier evidence-status.json remains the historical discovery attempt, not the
current model verdict. This sanitised projection does not publish private platform
inputs or upgrade any implementation/acceptance requirement to passing.

Create recovery is a separate proposed contract in
../docs/architecture/0002-create-recovery.txt. Its candidate input manifest is
create-recovery.candidate.json; it is not yet registered in the protected gate.
Local parser and independent row comparison covered 36 states, 900 rows and fourteen
removed-guard controls (including all four required starting states). Generated Bend inputs are retained outside Git. No Bend
kernel run, provider implementation correspondence or CLI acceptance is claimed.
The effect field is an abstract marker, not a count of HTTP/storage effects.
Principal authority, unique claim binding, atomicity, incarnation key derivation
and retained tombstone truth remain explicit platform and implementation duties.
The full central manifest already uses its 32-model limit; admission must preserve
all existing required models and reviewed execution bounds. Do not substitute this
candidate for previously qualified models or relabel it as a customer contract.

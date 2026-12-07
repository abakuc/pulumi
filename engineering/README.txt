Existing harness integration
Build the Go port with `cd engineering && go build -o EXTERNAL_PATH ./cmd/session-adapter`.
Supply its pinned operator configuration JSON and configuration SHA256 as arguments.
Session: engineering/session.json uses Vinculum Workflow, Journal, pinned program
transport and frozen context. session-adapter-go is a provider-specific deterministic
check adapter, not an execution engine. Install an immutable reviewed copy outside
candidate source, pin it and supply root/workspace/external evidence arguments.
The operator must also pin its interpreter and the shared evaluator/tool environment
when promoting this bootstrap adapter to protected qualification; file pins alone
do not authenticate its transitive dependencies or give it independent authority.

Commands (from this repository):
  make plan DATABASE=/operator/evidence/vinculum.sqlite RUN_ID=fresh-id PROVIDERS=/operator/pinned-providers.json
  ../vinculum/bin/vinculum workflow run --database /operator/evidence/vinculum.sqlite --id fresh-id --approved-packet EXACT_PLAN_DIGEST
  make status DATABASE=/operator/evidence/vinculum.sqlite RUN_ID=fresh-id
Build ../vinculum/bin/vinculum with `make build` in abakuc/vinculum; its workflow
command runs in Go and needs no Python interpreter.

The executed attempt and packet are recorded in proofs/evidence-status.json.
The readiness node intentionally cannot authorise implementation; a future contract
review must replace this session with a new frozen execution packet. It must never
turn a manually edited managed_ready flag into authority.

Full delivery.candidate.json preserves the existing typed graph format and stage
ordering. Its named ports are not installed. Release, rig and review nodes need
actual protected adapters; the graph is not advertised as runnable or qualified.
Bounded repair uses existing Evolution/governed-node with separate attempt packets,
not cyclic workflow edges. Discovery findings are a typed input to subsequent nodes.
No model provider was called by the session; model tokens and model charges are zero.

The Go port performs discovery and parser checks only. Finite enumeration, generated
Bend artefacts, negative controls and kernel verdicts remain in the protected shared
ARM64 workflow. The earlier Python prototype was removed from the public source;
its discovery output was compared exactly and its historical evidence is retained.

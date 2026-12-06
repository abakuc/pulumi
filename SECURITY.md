# Security

No provider is released. Do not use this experimental candidate against customer resources.
Report vulnerabilities privately through [GitHub Security Advisories](https://github.com/abakuc/pulumi/security/advisories/new).
Private reporting is enabled. Maintainer response procedures must be established
before a production release; no response-time commitment is claimed.

Provider contributions must use public authenticated contracts, preserve tenant
isolation, avoid secrets in diagnostics/state and keep privileged acceptance and
release workflows separate from untrusted pull requests.

The Go source is analysed by `.github/workflows/security.yml`, with pinned CodeQL
and toolchain versions. This replaces the initial automatic Python-only setup,
which could not analyse the Go replacement. The query suite is not reduced.
The replacement workflow must pass on the exact candidate before merge. The public
workflow receives no private platform source or deployment credentials.

The pinned Go vulnerability checker separately scans reachable provider dependencies
and retains its findings. Candidate packaging includes binary dependency SBOMs and
checksums. A passing scan describes the database at scan time; it is not a universal
security guarantee. Candidate provenance signing is isolated from pull-request jobs.

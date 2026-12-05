# Security

No provider is released. Do not use this scaffold against customer resources.
Public vulnerability reporting and a monitored private reporting destination must
be configured before publication; no support address is invented here.

Provider contributions must use public authenticated contracts, preserve tenant
isolation, avoid secrets in diagnostics/state and keep privileged acceptance and
release workflows separate from untrusted pull requests.

The Go source is analysed by `.github/workflows/security.yml`, with pinned CodeQL
and toolchain versions. This replaces the initial automatic Python-only setup,
which could not analyse the Go replacement. The query suite is not reduced.
The replacement workflow must pass on the exact candidate before merge. The public
workflow receives no private platform source or deployment credentials.

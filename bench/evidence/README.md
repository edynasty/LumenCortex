# Archived Verification Evidence Bundles

> **Status: Historical Archive.** These directories store historical integration, reliability, and independent-review evidence bundles captured between November and December 2026. They are the single source of truth for archived bundles (former duplicate mirrors under `docs/reviews/core/` were removed).

## Sanitization & Integrity Note

- All tracked text logs and manifests under `bench/evidence/` have been sanitized to remove local workstation paths (`<WORKSPACE_ROOT>`, `<USER_HOME>`), local hostnames (`<LOCAL_HOST>`), usernames (`<REDACTED_USER>`), and LAN IP addresses (`<REDACTED_PRIVATE_IP>`).
- Affected `SHA256SUMS` manifests were re-sealed after redaction; raw test counts, exit codes, and benchmark metrics remain unaltered.
- Per [`AGENTS.md`](../../AGENTS.md), routine iterations no longer commit new `SHA256SUMS`-sealed audit directories.

## Tracked Bundles

- `core-final-integration-20261124/` & `core-final-integration-postmerge-20261124/`
- `runtime-int-pre-reg-01-carbon-20261124/`
- `core-d5-f4-r2-production-v2-implementation-20261209/`
- `core-d5-f4-r2-projection22-engine-20261209/`
- `core-d5-f4-r2-specialized-ci-20261209/`
- `core-d5-f4-r2-final-test-astra-20261210/`
- `core-d5-f4-r2-final-test-neon-adjudication-20261210/`
- `core-d5-f4-r2-neon-eng01-08-remediation-20261210-continuation-v2/`
- `core-d5-f4-r2-owner-acceptance-publication-20261210/`
- `core-d5-f4-r2-three-p2-astra-20261210/`
- `core-runtime-reliability-astra-20261210/`
- `core-runtime-reliability-final-gates-20261210/`
- `core-runtime-reliability-neon-review-20261210/`
- `core-runtime-remediation-handoff-20261210/`

# Execution provenance and failures

Four local replays use the same hashed driver. `-run` contains exact literal function names, not prefixes. Normal and Race are separate commands. The output interpreter requires every named top-level and nested case to start and pass once, each package to finish, and no skipped, failed or unexpected case. Raw go-test JSON events and each terminal receipt are retained. Both selected TestMain implementations isolate user config; child tool processes use owned local fixtures. No real model/API credential is admitted to the driver environment.

Darwin uses a fresh detached checkout of the exact commit. The Debian Bookworm Linux/amd64 guest uses an existing cached image, a physically new detached Git checkout, five locally cached locked module versions, nonroot UID, no container network/caps, and tmpfs. The run is neither GitHub-hosted nor native Linux hardware/volume qualification. Local Go 1.26.5 darwin/arm64; proposed hosted and local guest toolchain Go 1.24.13 linux/amd64. The current workflow draft depends on a real separately approved GitHub registration; normal public runner visibility is not billing approval.

## Errors and refusals kept

- The first direct HTTPS link check reported a Python CA-chain error. It is recorded in PLATFORM_DISPATCH_REFERENCE.json; TLS verification was not disabled. The exact published rule was independently verified via the official github/docs API using GET; see PLATFORM_DISPATCH_REFERENCE_GITHUB.json.
- Connector waits on the two Darwin shells and the guest shell timed out before their local commands completed. A transport timeout was not counted as a successful test. Each eventual zero process exit and full read-back raw event record is recorded separately.
- All 3 deliberately invalid local checks (wrong evidenced checkout, modified private allowlist copy, unsupported all mode) failed before Go started. Those receipts are expected negative controls, not failed production tests.
- Remote read-only 404s for specialized workflow and the two branch refs are preserved in the inventory, not treated as dispatch attempts. Historical 030/031 remain NOT_RUN.
- No original or historical full conformance runs, no offending cases, no cloud or paid dispatch, no settings changes, no runtime enablement.

## Guest wrapper receipt

The guest wrapper did not deliver a complete outer status at the time of sealing. The two in-guest driver receipts and all recorded go-test terminal events were checked directly; no outer success is inferred.

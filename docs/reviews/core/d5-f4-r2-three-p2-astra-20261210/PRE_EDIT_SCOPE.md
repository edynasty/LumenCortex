# Pre-edit scope

Implementation: Dot gpt-6.2-astra, reasoning max, using direct CodeBridge. Only SUCC-01/02/03.

Allowed production files: config/catalog_trust_transaction.go, config/catalog_participant.go, internal/mcp/catalog_scope_transaction.go, internal/mcp/catalog_scope_writer.go. New positive tests: config/catalog_three_p2_test.go, internal/mcp/catalog_three_p2_test.go, internal/daemon/catalog_three_p2_test.go. A restricted external test overlay may exercise existing Engine fixtures, without writing runtime source. No other production tables, schemas, workflows, existing test or earlier evidence change.

Reviewed production 1b43f0fddbd523f3b04af8b571750784263cb7b8, tree 172f628cccc67da22e3aa53d1818a0686de50821, parent 6bdbb4fdafa552aa0b973e593836f8907f95f8ff. Its evidence-only direct child 0efc89da52f532e62cd2c9dd3bf0840e1fabec1a, tree 9535038b3bd9f28e3ce26376ca19ef99e7fa6dfe, is the start of fix/core-d5-f4-r2-three-p2-astra-20261210. Prior Neon review: 40/40 entries and 41 files each side, byte-identical; original manifest b50f5a77c93141bfaccc1c6a39db58457dbfb53bc2dba01ed1f3f8ce44df4812. Runtime remains BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE / RUNTIME_REGRESSION_UNRESOLVED, deployment blocked and HP2 not integrated.

The pre-existing ordinary publication checkout was clean at the verified evidence tip. No active hooks, core.hooksPath override, signing, fsmonitor, push mirroring or default tag following. Normal Git operations only. No modification to the primary project's optional RepoWiki hooks or any Git configuration. No paid/external agents, evaluator run, reviewer contact, merge, tag or release. Candidate feature ref is outside the four inherited workflow triggers; no full-suite dispatch. Safety and skipped gates will be reported separately.

# WP-R2: Normal 224

This is the 12-minute *package* timeout, not a 12-minute timeout in T3B. Source JSONL SHA-256: 9578d47c6065402224a4962b4e513e66d047c6bef52821f2f49014bedf0a7e77.

- Package 720.634 s. 234 top-level starts; 230 passed, 3 explicitly skipped, zero assertion failures. One top-level start has no terminal event: TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix.
- Completed top-level Elapsed values sum to 719.750 s. T3B's run event arrived 720.430 s after the Go JSON start event, leaving about 0.204 s to the package result. These are wrapper observations, not a new internal timeout setting. A process/SQL setup stack at deadline is not evidence of a deadlock.
- The selected non-adversarial T3B cases covered ordinary tracked and clean-filtered file writes, idempotent rewrite, real Git staging/setup, stdio test MCP setup, and shutdown. They completed under a 2m diagnostic ceiling. A separately instrumented idempotent case showed the measured process group empty after Go returned. These are targeted samples only: not all T3B scenarios, not a proof of no possible leak.
- All three purportedly unfinished helpers instead have terminal skip records; there were no helper-enabled environment values in this targeted check.
- Classification: cumulative suite cost exhausted the *historical* 12m budget. This accounts for the timeout without proving the remainder would pass or excluding unrelated contamination. No independent production or harness defect was established for R2. No timer, test, or production code was altered for R2.

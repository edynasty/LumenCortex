# WP-R3: Race 234

Raw SHA-256 e43c04fccbc87aa0fa19da080389c087d658edbfa3fe08238f88bb705ea7ffb3. The run had TWO distinct failures: a real retention assertion, then a package-wide timeout. A test assertion failure is not a Go race detector report.

- Package 720.708 s. 215 top-level starts; 210 passed, 3 explicitly skipped, 1 failed (the R1 test), 1 active at timeout. No recorded WARNING: DATA RACE.
- Completed top-level Elapsed values sum to 718.640 s. TestCognitiveReverificationPreservesOriginalInvalidation began at 719.368 s on the JSON event clock, about 1.340 s before the package result. It did not consume 12 minutes. SQL, scheduler, diagnostic and subprocess goroutines sampled at timeout alone prove neither a leak nor causation.
- The complete named cognitive test used a local mock and ordinary port/config fixture. It passed under -race in isolation; group sampling of a separate execution found no process group members left after exit. No Cognitive production change. This does not prove unrelated package-level cleanup is correct.
- TestCapabilityExecutionArms, TestHelperChildRecoveryGrantCrash and TestHelperCognitionPosture already terminated as SKIP in both histories. In the default environment the three entrypoints again skipped explicitly in both modes. No claim is made that all opt-in child process modes were exercised.
- Source cost and sampled elapsed times support cumulative budget exhaustion; Race overhead may change throughput, but concurrent machine load and different test prefixes preclude attributing a precise slowdown. R1 is not needed to explain either package deadline (Normal had no assertion). No evidence establishes a second production failure, a hang in the last test, or an R1-caused leak.

# NEON-F4R2-3P2-01: local test-only candidate

**Status: test fixed and frozen; requested 12/12 matrix is incomplete. No independent verdict, READY designation, remote publication, or reviewer dispatch.**

Only `TestThreeP2SettledMembership` in `config/catalog_three_p2_test.go` changed. The immutable test commit is `cac6b671d12e4ce31c1615b0c560662632e0c0d0`, tree `0a0b13ec9619017da4f94e1c250c7ffad964302a`, immediate parent `86d680654cdbf2c65494317422f837f59d71974a`. All production source is byte-identical to Neon's reviewed `1d19e3df5edca8848ed7d62f520f52c92b1b14f8`. The cumulative diff excluding the predecessor's two evidence directories contains exactly the test file.

## What changed

The contradiction case cannot leave a stale membership bit in a later case. Each count case constructs its own observation and table, proves that exact reconstruction failed, and checks the visible row bit before evaluating the production method. The numeric cases have no visible contradiction; the separate contradiction case has spare missing capacity and therefore cannot pass accidentally on the count check. The original unrelated-disappearance recovery coverage remains. A separate real-directory instance parks the old object, establishes a distinct physical identity at the same spelling, asserts the read-only predicate's decision, and then checks the unchanged journal's actual recovery result. Both filesystem instances check original config and journal bytes on cleanup.

| Observable input | Expected outcome |
|---|---|
| Fully visible, exactly reconstructed set | Accepted; real settled recovery succeeds |
| 1 unseen active row, 0 missing spellings | Rejected |
| 1 unseen, 2 missing | Accepted |
| 1 unseen, 1 missing | Rejected |
| 2 unseen, 1 missing | Rejected |
| 0 unseen, 1 missing, mismatched visible row | Rejected by the visible-row check |
| Untracked directory replaced while old inode is still parked; all tracked rows remain live, 0 missing | Rejected by the consistency check and fixed journal recovery; original bytes retained |

## Verification

Darwin/arm64, offline Go 1.26.5, uncached: focused Normal and Race each 8/8 run/pass events including the parent; unfiltered `./config` Normal and Race each 141/141 (102 top-level). No skips or failures in the four required config runs. Two optional full positive scope-observation controls (not part of these config gates) hit the 45-second outer command timeout before the package terminal event. Partial raw logs are retained; neither is a pass or a mutation. The named scope positive control separately completed. See `REGRESSION_RESULTS.json` and raw streams. The focused precommit result is separate from the authoritative clean-commit runs.

The **same two original comparator variants** and unfiltered package selection were run on both exact source commits. Both survived 134/134 test events on the predecessor. On the candidate, TRUE was killed by the inode, zero-missing, positive-equality and above-bound leaves; LEQ by the inode (0 == 0) and positive-equality leaves. Neither produced a build error, timeout, panic or unrelated failure. Parent error events are not counted as independent leaf assertions.

Candidate original matrix: **10 behaviorally KILLED, 2 NOT_RUN**, not 12/12. The two omitted entries would disable actual pending-state protection on the trust/scope recovery paths. The unmodified positive suite is supporting coverage, not a substitute mutation kill. No historical witness was replayed; the independent predecessor's SHA-verified seven flips remain historical. The authority-guard removals and historical witness runners were not executed. A proposed historical-witness runner was declined before it was written, and no alternative route was attempted. The previous finding, mutation statuses and raw witness log remain intact.

## Gates outside this change

Runtime: `RUNTIME_REGRESSION_UNRESOLVED`; causality: `BASELINE_FAILURE_SUPPORTED_BY_EVIDENCE`. Deployment: `D5_F4_R2_DEPLOYMENT_ADMISSION_BLOCKED`. HP2: `NOT_INTEGRATED`. Full-repository Normal/Race, Hosted CI and native Linux/Windows were NOT_RUN. No push attempted for this candidate, no main merge, tags, release, paid requests or external reviewer. SUCC-01/03 were closed by Neon on the prior source; this is not an independent closure of SUCC-02.

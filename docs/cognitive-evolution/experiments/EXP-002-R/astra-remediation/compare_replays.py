#!/usr/bin/env python3
"""Compare new and original artifacts by task. Never write experiment input files."""
import hashlib
import json
from pathlib import Path
import sys


def read(path):
    raw = Path(path).read_bytes()
    return json.loads(raw), hashlib.sha256(raw).hexdigest()


def tasks(report):
    by_id = {record["taskId"]: record for record in report["tasks"]}
    if len(by_id) != len(report["tasks"]):
        raise ValueError("duplicate task identity")
    return by_id


def identities(task):
    return {k: task.get(k) for k in ("preForkWorkspaceHash", "preForkConvPrefixHash", "preForkFullSnapshotHash", "canonicalLogicalSnapshotHash", "environmentFingerprint")}


def main():
    old, original_hash = read(sys.argv[1]); a, sha_a = read(sys.argv[2]); b, sha_b = read(sys.argv[3]); t0, t1, t2 = map(tasks, (old, a, b))
    if not (set(t0) == set(t1) == set(t2)):
        raise ValueError("task set differs from frozen cohort")
    compare_fields = ("initialGitCommitSha", "forkStatus", "armOrder", "primaryPairOutcome", "placeboPairOutcome")
    rows = []
    for tid in sorted(t0):
        origin, first, second = t0[tid], t1[tid], t2[tid]
        r = {"taskId": tid, "historical": identities(origin), "candidate": identities(first), "replayIdentityEqual": identities(first) == identities(second),
             "historicalProtocolDelta": {k: [origin.get(k), first.get(k)] for k in compare_fields if origin.get(k) != first.get(k)},
             "replayProtocolDifferences": [k for k in compare_fields if first.get(k) != second.get(k)]}
        rows.append(r)
    bill_fields = ("proxyTotalRequests", "proxyTotalPromptTokens", "proxyTotalCachedTokens", "proxyTotalCompletionTokens", "proxyTotalTokens")
    bill = [{k: doc[k] for k in bill_fields} for doc in (old,a,b)]
    report = {"originalSha256": original_hash, "candidateSha256": sha_a, "separateReplaySha256": sha_b, "meteringOriginalNewReplay": bill, "tasks":rows}
    failures = []
    for doc in (a,b):
        if not (doc["referenceFixtureDriven"] and doc["exp002rStatus"] == "NOT_READY" and doc["allowPaidNetwork"] is False and doc["totalTasksAttempted"] == 20 and doc["totalEligibleForks"] == 17 and doc["totalUnmatchedNoPrecedentTasks"] == 3 and doc["totalPreforkInfraErrors"] == 0): failures.append("unauthorized or incomplete fixture run")
        if not all(x["outcomeCategory"] in ("verifier_passed", "verifier_failed") and not x["infraIncomplete"] for t in doc["tasks"] for x in t.get("arms",{}).values()): failures.append("unexpected incomplete arm in reference fixture")
    if any(not r["replayIdentityEqual"] or r["replayProtocolDifferences"] for r in rows) or bill[1] != bill[2]: failures.append("independent candidate replays disagree")
    report["candidateChecks"]=failures
    print(json.dumps(report, indent=2))
    if failures: raise SystemExit(1)


if __name__ == "__main__":
    main()

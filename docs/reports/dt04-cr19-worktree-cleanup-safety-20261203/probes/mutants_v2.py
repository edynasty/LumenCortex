#!/usr/bin/env python3
"""DT04-CR-19 Final Contract Closure mutation check (20 mutants across Workpacks A-D).
Each mutant edits one guard in an isolated copy of the candidate and runs the targeted tests
that should catch it. A mutant is KILLED when a named test fails (--- FAIL).
Usage: mutants_v2.py <candidate-dir> [mutant-names...]"""
import json, os, shutil, subprocess, sys, tempfile

SRC = sys.argv[1]
RT = "runtime/worktree_safety.go"
VAULT = "runtime/worktree_quarantine_vault.go"
MUTANTS = [
    ("m1-bare-keepbranch-deletes-ignored", RT,
     "case hasIgnored && (!opts.KeepBranch || !expectHasCompleteCheckoutWitness(in, opts.Expect)):",
     "case hasIgnored && !opts.KeepBranch:",
     "./runtime", "TestCR19BareKeepBranch|TestIgnoredFilesStopTheSafeDefault"),
    ("m2-no-tree-witness", "internal/repository/worktree_tree_witness.go",
     "fmt.Fprintf(h, \"\\x00tree\\x00root=%s\\x00\", rootEntryIdentity(root))",
     "return treeWitnessStats{}, \"\", nil; fmt.Fprintf(h, \"\\x00tree\\x00root=%s\\x00\", rootEntryIdentity(root))",
     "./runtime", "TestCR19ConfirmationsGoStale|TestCR19ReplacedCheckout"),
    ("m3-quarantine-not-verified", RT,
     "if head == in.Head && status.Digest == in.StatusDigest && status.Unverifiable == in.Unverifiable &&",
     "if true || head == in.Head && status.Digest == in.StatusDigest && status.Unverifiable == in.Unverifiable &&",
     "./runtime", "TestCR19WriteBeforeRemoval"),
    ("m4-move-over-existing-destination", "internal/repository/worktree.go",
     "if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {",
     "if _, err := os.Lstat(to); false && !errors.Is(err, os.ErrNotExist) {",
     "./runtime ./internal/repository", "TestCR19RecreatedPath|TestWorktreeDigestSurvivesTheQuarantine"),
    ("m5-no-quarantine-recovery", RT,
     "if err := e.recoverQuarantine(ctx, identity.Path); err != nil {",
     "if err := error(nil); err != nil {",
     "./runtime", "TestCR19InterruptedQuarantine|TestCR19RealProcessSIGKILL"),
    ("m6-branch-deleted-under-another-checkout", RT,
     "if !w.Detached && w.Branch == branch {",
     "if false && w.Branch == branch {",
     "./runtime", "TestCR19BranchDeletion"),
    ("m7-branch-delete-without-cas", RT,
     "plan.expectBranchHead = in.Head",
     "plan.expectBranchHead = \"\"",
     "./runtime", "TestCR19BranchDeletion"),
    ("m8-unbindable-inspection-honoured", RT,
     "bindable := !in.Exists || (in.Unverifiable == \"\" && !in.IgnoredTruncated)",
     "bindable := true",
     "./runtime", "TestCR19IncompleteInspection"),
    ("m9-expect-mismatch-ignored", RT,
     "if !ownerExpectMatches(in, opts.Expect) {\n\t\t\t\treturn refuse(ErrWorktreeChanged)",
     "if false && !ownerExpectMatches(in, opts.Expect) {\n\t\t\t\treturn refuse(ErrWorktreeChanged)",
     "./runtime", "TestCR19ConfirmationsGoStale|TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries"),
    ("m10-witness-limit-ignored", "internal/repository/worktree_tree_witness.go",
     "if stats.entries > worktreeTreeEntryLimit {",
     "if false && stats.entries > worktreeTreeEntryLimit {",
     "./internal/repository", "TestWorktreeDigestPastTheBound"),
    ("m11-host-mapping-dropped", "host/errors.go",
     "\t{runtime.ErrWorktreeIgnored, hostapi.CodePreconditionFailed},\n",
     "",
     "./host", "TestCR19Host"),
    ("m12-confirmation-applied-to-uncertain-binding", RT,
     "\tcase WorktreeUncertain:\n\t\tif opts.Expect != nil && !uncertainExpectMatches(in, opts.Expect) {",
     "\tcase WorktreeUncertain:\n\t\tif false && opts.Expect != nil && !uncertainExpectMatches(in, opts.Expect) {",
     "./runtime", "TestCR19OwnerConfirmation|TestCR19ConfirmationNeedsTheOwner"),
    ("m13-confirmation-applied-without-a-worktree", RT,
     "\tcase \"\":\n\t\tif opts.Discard != nil {",
     "\tcase \"\":\n\t\tif false && opts.Discard != nil {",
     "./runtime", "TestCR19ConfirmationNeedsTheOwner"),
    ("m14-default-expect-widens-to-delete-ignored", RT,
     "case hasIgnored && (!opts.KeepBranch || !expectHasCompleteCheckoutWitness(in, opts.Expect)):",
     "case hasIgnored && !expectHasCompleteCheckoutWitness(in, opts.Expect):",
     "./runtime", "TestCR19UnifiedExpectationPreconditionsAcrossModesAndEntries|TestCR19IncompleteInspection"),
    ("m15-host-v12-leaks-v13-delete-confirm-cap", "host/handlers.go",
     "return isV13OnlyAddedCapability(c.Name)\n\t\t})",
     "return false && isV13OnlyAddedCapability(c.Name)\n\t\t})",
     "./host", "TestCR19HostV13VersionAndCapabilityNegotiation"),
    ("m16-host-v13-client-drops-delete-confirm-guard", "hostclient/client.go",
     "if req.Expect != nil || len(req.RequiredCapabilities) > 0 {",
     "if false && (req.Expect != nil || len(req.RequiredCapabilities) > 0) {",
     "./hostclient", "TestV12ServerCannotSilentlyDropDeleteExpect"),
    ("m17-post-move-vault-witness-check-disabled", VAULT,
     "if werr != nil || afterWitness.Unverifiable != \"\" || afterWitness.Digest != status.TreeWitness {",
     "if false && (werr != nil || afterWitness.Unverifiable != \"\" || afterWitness.Digest != status.TreeWitness) {",
     "./runtime", "TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved|TestCR19RealProcessCWDCreateFileAfterVerifyQuarantineIsCaughtAndPreserved"),
    ("m18-vault-safe-gc-deletes-drifted-entry", VAULT,
     "\t\tcheckout := filepath.Join(entryDir, \"checkout\")\n\t\tlive, werr := repository.ComputeWorktreeTreeWitness(checkout)\n\t\tif werr != nil || live.Unverifiable != \"\" || live.Digest != meta.TreeWitnessDigest {\n\t\t\te.markEntryDriftedLocked(entryDir, &meta, live.Digest, now)\n\t\t\tres.Drifted = append(res.Drifted, id)\n\t\t\tcontinue\n\t\t}\n\t\tpurgingDir := filepath.Join(vaultDir, quarantinePurgingPrefix+id)\n\t\tif err := os.Rename(entryDir, purgingDir); err != nil {\n\t\t\tres.Kept = append(res.Kept, id)\n\t\t\tcontinue\n\t\t}\n\t\trecheck, rerr := repository.ComputeWorktreeTreeWitness(filepath.Join(purgingDir, \"checkout\"))\n\t\tif rerr != nil || recheck.Unverifiable != \"\" || recheck.Digest != meta.TreeWitnessDigest {\n\t\t\t_ = os.Rename(purgingDir, entryDir)\n\t\t\te.markEntryDriftedLocked(entryDir, &meta, recheck.Digest, now)\n\t\t\tres.Drifted = append(res.Drifted, id)\n\t\t\tcontinue\n\t\t}",
     "\t\tpurgingDir := filepath.Join(vaultDir, quarantinePurgingPrefix+id)\n\t\tif err := os.Rename(entryDir, purgingDir); err != nil {\n\t\t\tres.Kept = append(res.Kept, id)\n\t\t\tcontinue\n\t\t}",
     "./runtime", "TestCR19RealProcessOpenFDWriteAfterVerifyQuarantineIsCaughtAndPreserved|TestCR19QuarantineVaultBoundsSafeGCAndWitnessCASPurge"),
    ("m19-vault-quota-check-disabled", VAULT,
     "if entries+1 > maxEntries || usedBytes+status.TotalBytes > maxBytes {\n\t\t\treturn \"\", &WorktreeRefusal{Err: ErrQuarantineVaultFull",
     "if false && (entries+1 > maxEntries || usedBytes+status.TotalBytes > maxBytes) {\n\t\t\treturn \"\", &WorktreeRefusal{Err: ErrQuarantineVaultFull",
     "./runtime", "TestCR19QuarantineVaultBoundsSafeGCAndWitnessCASPurge"),
    ("m20-receipt-stage-ignores-side-effect-flag", RT,
     "pre := !ce.SideEffectStarted && !ce.DirectoryRemoved && !ce.Quarantined && !ce.QuarantineKept && !ce.PrivacyFenced &&",
     "pre := true &&",
     "./runtime", "TestCR19CleanupErrorStageAndSideEffectClassification"),
]

env = os.environ.copy()
env.pop("GOFLAGS", None)
results = []
MUTANTS.insert(0, ("m0-unmutated-baseline", RT, "const quarantinePrefix = ", "const quarantinePrefix = ",
                   "./runtime ./internal/repository ./host ./hostclient",
                   "TestCR19|TestWorktreeDigest|TestIgnoredFilesStopTheSafeDefault|TestV12ServerCannotSilentlyDropDeleteExpect"))
only = set(sys.argv[2:])
for name, path, old, new, pkg, run in MUTANTS:
    if only and name not in only:
        continue
    work = tempfile.mkdtemp(prefix="cr19-" + name + "-")
    shutil.copytree(SRC, work, dirs_exist_ok=True, ignore=shutil.ignore_patterns(".git", "reports"))
    p = os.path.join(work, path)
    body = open(p).read()
    if body.count(old) != 1:
        results.append({"mutant": name, "verdict": "NOT_APPLIED", "reason": f"pattern count {body.count(old)}"})
        print(name, "NOT_APPLIED", f"pattern count {body.count(old)}", flush=True)
        shutil.rmtree(work, ignore_errors=True)
        continue
    open(p, "w").write(body.replace(old, new))
    proc = subprocess.run(["go", "test", "-count=1", "-run", run, *pkg.split()], cwd=work, env=env, capture_output=True, text=True, timeout=900)
    out = proc.stdout + proc.stderr
    verdict = "INVALID_SETUP" if "[setup failed]" in out else ("KILLED" if proc.returncode != 0 and "--- FAIL" in out else ("SURVIVED" if proc.returncode == 0 else "INVALID_OTHER"))
    fails = [l.strip() for l in out.splitlines() if l.startswith("--- FAIL") or "build failed" in l or l.startswith("FAIL")][:6]
    results.append({"mutant": name, "file": path, "tests": run, "exit": proc.returncode, "verdict": verdict, "evidence": fails})
    print(name, verdict, fails[:2], flush=True)
    shutil.rmtree(work, ignore_errors=True)
print(json.dumps(results, indent=2))

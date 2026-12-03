#!/usr/bin/env python3
"""DT04-CR-19 mutation check. Each mutant edits one guard in an isolated copy of the candidate and runs the tests
that should catch it. A mutant is KILLED when the build or a named test fails. Usage: mutants.py <candidate-dir>"""
import json, os, shutil, subprocess, sys, tempfile

SRC = sys.argv[1]
RT = "runtime/worktree_safety.go"
MUTANTS = [
    ("m1-bare-keepbranch-deletes-ignored", RT,
     "case len(in.IgnoredFiles) > 0 && opts.Expect == nil:", "case len(in.IgnoredFiles) > 0 && !opts.KeepBranch:",
     "./runtime", "TestCR19BareKeepBranch|TestIgnoredFilesStopTheSafeDefault"),
    ("m2-no-tree-witness", "internal/repository/worktree.go",
     "reason, err := writeTreeWitness(s.workspace, hash)", "reason, err := \"\", error(nil)",
     "./runtime", "TestCR19ConfirmationsGoStale|TestCR19ReplacedCheckout"),
    ("m3-quarantine-not-verified", RT,
     "if head == in.Head && status.Digest == in.StatusDigest && status.Unverifiable == in.Unverifiable {", "if true {",
     "./runtime", "TestCR19WriteBeforeRemoval"),
    ("m4-move-over-existing-destination", "internal/repository/worktree.go",
     "if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {", "if _, err := os.Lstat(to); false && !errors.Is(err, os.ErrNotExist) {",
     "./runtime ./internal/repository", "TestCR19RecreatedPath|TestWorktreeDigestSurvivesTheQuarantine"),
    ("m5-no-quarantine-recovery", RT,
     "if err := e.recoverQuarantine(ctx, identity.Path); err != nil {", "if err := error(nil); err != nil {",
     "./runtime", "TestCR19InterruptedQuarantine"),
    ("m6-branch-deleted-under-another-checkout", RT,
     "if !w.Detached && w.Branch == branch {", "if false && w.Branch == branch {",
     "./runtime", "TestCR19BranchDeletion"),
    ("m7-branch-delete-without-cas", RT,
     "plan.expectBranchHead = in.Head", "plan.expectBranchHead = \"\"",
     "./runtime", "TestCR19BranchDeletion"),
    ("m8-unbindable-inspection-honoured", RT,
     "bindable := !in.Exists || (in.Unverifiable == \"\" && !in.IgnoredTruncated)", "bindable := true",
     "./runtime", "TestCR19IncompleteInspection"),
    ("m9-expect-mismatch-ignored", RT,
     "case opts.Expect != nil && (opts.Expect.Head != in.Head || opts.Expect.StatusDigest != in.StatusDigest):",
     "case false && opts.Expect != nil:",
     "./runtime", "TestCR19ConfirmationsGoStale"),
    ("m10-witness-limit-ignored", "internal/repository/worktree_tree_witness.go",
     "if count > worktreeTreeEntryLimit {", "if false {",
     "./internal/repository", "TestWorktreeDigestPastTheBound"),
    ("m11-host-mapping-dropped", "host/errors.go",
     "\t{runtime.ErrWorktreeIgnored, hostapi.CodePreconditionFailed},\n", "",
     "./host", "TestCR19Host"),
    ("m12-confirmation-applied-to-uncertain-binding", RT,
     "\tcase WorktreeUncertain:\n\t\tif opts.Expect != nil {", "\tcase WorktreeUncertain:\n\t\tif false && opts.Expect != nil {",
     "./runtime", "TestCR19OwnerConfirmation|TestCR19ConfirmationNeedsTheOwner"),
    ("m13-confirmation-applied-without-a-worktree", RT,
     "if opts.Discard != nil || opts.Expect != nil {\n\t\t\t// A confirmation was given", "if false {\n\t\t\t// A confirmation was given",
     "./runtime", "TestCR19ConfirmationNeedsTheOwner"),
]

results = []
MUTANTS.insert(0, ("m0-unmutated-baseline", RT, "const quarantinePrefix = ", "const quarantinePrefix = ", "./runtime ./internal/repository ./host", "TestCR19|TestWorktreeDigest|TestIgnoredFilesStopTheSafeDefault"))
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
        continue
    open(p, "w").write(body.replace(old, new))
    proc = subprocess.run(["go", "test", "-count=1", "-run", run, *pkg.split()], cwd=work, capture_output=True, text=True, timeout=900)
    out = proc.stdout + proc.stderr
    verdict = "INVALID_SETUP" if "[setup failed]" in out else ("KILLED" if proc.returncode != 0 and "--- FAIL" in out else ("SURVIVED" if proc.returncode == 0 else "INVALID_OTHER"))
    fails = [l.strip() for l in out.splitlines() if l.startswith("--- FAIL") or "build failed" in l or l.startswith("FAIL")][:6]
    results.append({"mutant": name, "file": path, "tests": run, "exit": proc.returncode, "verdict": verdict, "evidence": fails})
    print(name, verdict, fails[:2], flush=True)
    shutil.rmtree(work, ignore_errors=True)
print(json.dumps(results, indent=2))

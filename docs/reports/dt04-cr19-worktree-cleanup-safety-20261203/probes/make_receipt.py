#!/usr/bin/env python3
"""Builds TEST_RECEIPT.json from the logs. Usage: make_receipt.py <report-dir> <code-commit> <code-tree>"""
import json, os, re, sys

D, COMMIT, TREE = sys.argv[1], sys.argv[2], sys.argv[3]
L = os.path.join(D, "logs")


def exit_of(name):
    p = os.path.join(L, "gates", name + ".exit")
    return int(open(p).read().strip()) if os.path.exists(p) else None


def count(path, pattern):
    p = os.path.join(L, path)
    return len(re.findall(pattern, open(p).read(), re.M)) if os.path.exists(p) else None


def mutants(path):
    p = os.path.join(L, path)
    text = open(p).read()
    start = text.find("\n[\n")
    return json.loads(text[start + 1:]) if start >= 0 else []


gates = {}
for name, note in [
    ("g01-gofmt-changed", "gofmt -l on every Go file changed since 9ccc2007"),
    ("g02-mod-verify", ""),
    ("g03-build", "go build ./..."),
    ("g04-vet", "go vet ./... (darwin/arm64)"),
    ("g05-linux-build", "GOOS=linux GOARCH=amd64 go build ./..."),
    ("g06-linux-vet", "fails only in internal/migrate, internal/session test files (cgo-only sqlite3 symbols, CGO_ENABLED=0 cross); identical on base 9ccc2007: g06b-g08b; all other packages: g06c-g08c"),
    ("g07-windows-build", "GOOS=windows GOARCH=amd64 go build ./..."),
    ("g08-windows-vet", "same pre-existing cause as g06"),
    ("g09-test-full", "go test -count=1 -timeout 45m ./... (first attempt with the default 10m timeout: g09a, runtime package timed out at 600s; runtime needs 870-1320s, as in earlier HP-P2 wide runs)"),
    ("g10-race-full", "go test -race -count=1 -timeout 60m ./..."),
    ("g11-release-check-local", "scripts/release-check.sh --mode local --allow-dirty --skip-tests on 3a31c69f; untracked files are this evidence directory only; tests covered by g09/g10"),
]:
    gates[name] = {"exit": exit_of(name), "log": f"logs/gates/{name}.log", **({"note": note} if note else {})}

final_mutants = mutants("06-mutants-final.log")
receipt = {
    "requirement": "DT04-CR-19",
    "implementer": "Claude Opus 5.5 (local-anthropic/combo/claude-opus-5-5)",
    "independentPass": "NOT_CLAIMED",
    "baseline": {"commit": "9ccc20075de0f07d472e2d250348a4cb66df616c", "tree": "e593758203bd14fa50c567178dd4fd956f8f8f9b"},
    "candidate": {"branch": "fix/core-dt04-cr19-worktree-cleanup-safety-20261203", "codeCommit": COMMIT, "codeTree": TREE},
    "host": {"os": "darwin/arm64", "go": os.popen("go version").read().strip(), "git": os.popen("git --version").read().strip()},
    "red": {"log": "logs/01-red-base-9ccc2007.log", "base": "9ccc2007", "failingTests": count("01-red-base-9ccc2007.log", r"^--- FAIL")},
    "green": {"log": "logs/02-green-candidate-final.log", "passingTopLevel": count("02-green-candidate-final.log", r"^--- PASS"), "failing": count("02-green-candidate-final.log", r"^--- FAIL")},
    "desktopConsumer": {
        "desktop": "3170af81d405e6759393d28a1433185f511e779c",
        "residualWindowProbe": {"log": "logs/03-desktop-residual-window-probe-final.log", "passed": count("03-desktop-residual-window-probe-final.log", r"^--- PASS: TestOpusTCResidualWindowAfterRereadIsCoreCR19")},
        "backendDeleteWorktree": {"log": "logs/04-desktop-backend-delete-worktree-final.log", "ok": count("04-desktop-backend-delete-worktree-final.log", r"^ok\s")},
        "note": "isolated copy with go.mod replace to the candidate; not Desktop Gate A sign-off",
    },
    "mutation": {
        "log": "logs/06-mutants-final.log",
        "verdicts": {m["mutant"]: m["verdict"] for m in final_mutants},
        "history": ["logs/05-mutants.log (pre-final code, m4 equivalent)", "logs/05b-mutants-m4-rerun.log", "logs/05c-mutants-ac05.log"],
    },
    "gates": gates,
    "notRun": [
        "native linux test run (build tag darwin||linux code compiled and vetted for linux only)",
        "native windows test run",
        "hosted CI",
        "scripts/release-check.sh --mode release (needs a release tag; not authorised)",
        "process-kill fault injection inside the quarantine step",
        "HP-P2 integrated build (separate branch; integration requirements registered)",
    ],
    "supersededLogs": ["logs/gates-superseded-probe-placement/ (a probe stored as *_test.go under docs/ broke vet; renamed to .go.txt)", "logs/02-green-candidate.log, 03-…, 04-… (before the AC05 guard)"],
}
json.dump(receipt, open(os.path.join(D, "TEST_RECEIPT.json"), "w"), indent=2)
print(json.dumps({k: receipt[k] for k in ("red", "green", "gates")}, indent=1))

#!/usr/bin/env bash
# Exercise the two real execution paths without running all of runtime.
set -euo pipefail
cd "$(dirname "$0")/.."
events=$(mktemp "${TMPDIR:-/tmp}/lcx-runner.XXXXXX")
trap 'rm -f "$events"' EXIT

# The (?i) must reach the second alternative even though it is handled by
# go test, not by the runtime binary's -test.list. Include a short-mode skip.
scripts/test.sh --jobs=2 --short --json="$events" \
  --run='(?i)^testconcurrentpublishsubscribeandstats$|^testsystempromptfollowstherunpurpose$|^testr204measureprofile$' \
  ./runtime ./internal/agent
jq -es '
  [ .[] | select(.Test != null and (.Test | contains("/") | not) and
      (.Action == "pass" or .Action == "skip" or .Action == "fail")) | [.Test, .Action] ] | sort == [
    ["TestConcurrentPublishSubscribeAndStats", "pass"],
    ["TestR204MeasureProfile", "skip"],
    ["TestSystemPromptFollowsTheRunPurpose", "pass"]
  ]' "$events" >/dev/null

# A pass in the ordinary package must not mask an empty runtime selection.
if scripts/test.sh --jobs=2 --run='^TestSystemPromptFollowsTheRunPurpose$' ./runtime ./internal/agent >"$events" 2>&1; then
  echo 'empty runtime selection unexpectedly passed' >&2
  exit 1
fi
grep -q 'matched no runtime tests' "$events" || { cat "$events" >&2; exit 1; }

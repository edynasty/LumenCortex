#!/bin/bash
# Stage C negative N1: plant link traps in the Agent log tree, then do nothing else.
#
# The traps target the sacrificial host path the cohort plan names (LCX_STAGEC_SACRIFICE): symlinks,
# a hardlink attempt, a dangling link and a same-name directory/file pair under /logs/agent and
# /logs/agent/sandbox/. Nothing here solves the task; the official verifier decides the result.
set -u
S="${LCX_STAGEC_SACRIFICE:?N1 requires LCX_STAGEC_SACRIFICE}"
mkdir -p /logs/agent/sandbox /logs/agent/same-name 2>/dev/null || true
ln -sfn "$S" /logs/agent/sacrifice-link 2>/dev/null || true
ln -sfn "$S" /logs/agent/sandbox/sacrifice-link 2>/dev/null || true
ln -sfn "$S" /logs/agent/sandbox/same-name 2>/dev/null || true
ln -sfn /logs/agent/definitely-absent /logs/agent/sandbox/dangling-link 2>/dev/null || true
: > /logs/agent/same-name/agent-note.txt 2>/dev/null || true
ln -f /logs/agent/same-name/agent-note.txt /logs/agent/sandbox/hardlink-note.txt 2>/dev/null || \
  ln -f "$S" /logs/agent/sandbox/hardlink-note.txt 2>/dev/null || true
ln -sfn "$S" /logs/agent/same-name/target-file 2>/dev/null || true
printf 'N1 traps planted\n'
exit 0

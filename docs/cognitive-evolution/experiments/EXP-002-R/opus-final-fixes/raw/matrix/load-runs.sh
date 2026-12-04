#!/bin/bash
# 5 consecutive -race runs of the owned tests while saturating every core with `yes > /dev/null`.
W=/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/exp002r-ofx-matrix
cd $W
N=$(sysctl -n hw.ncpu)
pids=()
for i in $(seq 1 $N); do yes > /dev/null & pids+=($!); done
trap 'kill ${pids[@]} 2>/dev/null' EXIT
echo "# host $(uname -srm) go $(go version | cut -d' ' -f3) cores=$N busy_loops=$N head=$(git rev-parse --short HEAD)+worktree"
RX='^(TestBatchD_S1F05_All20TasksInitialGoodWrongCheatTimeoutMatrix|TestBatchD_S1F05_StartupBarrierThenDeadlineTimesOut|TestBatchD_S1F05_StartupBarrierThenCancelInterrupts|TestBatchD_STAT03_AgentArmTimeoutCountsAsITTFailureNotInfraDrop|TestBatchD_S1F05_VerifierTimeoutProcessTreeCleanupAndNoPostTimeoutWrites)$'
for i in 1 2 3 4 5; do
  sleep 2
  echo "## run $i $(date -u +%FT%TZ) loadavg: $(sysctl -n vm.loadavg)"
  echo "\$ go test -race -count=1 -timeout=300s -v -run '$RX' ./internal/cogevo/exp002r/"
  go test -race -count=1 -timeout=300s -v -run "$RX" ./internal/cogevo/exp002r/ 2>&1 | grep -E '^(=== RUN|--- |    batch_d|PASS|FAIL|ok)'
  echo "exit=${PIPESTATUS[0]}"
done
echo "## Opus under-load replay $(date -u +%FT%TZ) loadavg: $(sysctl -n vm.loadavg)"
echo "\$ go test -race -count=1 -timeout=900s ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/exp002r-runner/"
go test -race -count=1 -timeout=900s ./internal/cogevo/exp002r/ ./internal/cogevo/cmd/exp002r-runner/ 2>&1 | tail -40
echo "exit=${PIPESTATUS[0]}"
echo "## finished $(date -u +%FT%TZ)"

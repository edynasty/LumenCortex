package jobs

import (
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/shell"
)

const leaseTailBytes = 1024

// Set up counters before either writer becomes visible to the process. The
// foreground's activity is merged separately, not reconstructed from totals.
func prepareLeaseOutput(job Job, out *jobOutput) {
	if job.Source == session.JobSourceAgent && job.Timeout == 0 {
		out.stdout.recent = &shell.OutputActivity{}
		out.stderr.recent = &shell.OutputActivity{}
	}
}

func (rj *runningJob) observe(s LeaseSnapshot) LeaseSnapshot {
	now := time.Now()
	s.Elapsed = now.Sub(rj.lease.started)
	s.Alive = commandAlive(rj.cmd)
	stdout, n, outTotal := rj.output.stdout.activity(now)
	stderr, m, errTotal := rj.output.stderr.activity(now)
	s.StdoutTail, s.StderrTail = stdout, stderr
	s.RecentBytes = n + m
	s.outputBytes = outTotal + errTotal
	if pre := rj.lease.foreground; pre != nil {
		s.RecentBytes += pre.Recent(now)
	}
	s.Interactive = looksInteractive(stdout) || looksInteractive(stderr)
	return s
}

func (s *outStream) activity(now time.Time) (string, int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tail := s.tail[max(0, len(s.tail)-leaseTailBytes):]
	return strings.ToValidUTF8(string(tail), ""), s.recent.Recent(now), s.total
}

// A prompt is evidence for the judge, not a reason to stop a command. Avoid
// matching old prompts in the middle of a stream or a completed log line.
func looksInteractive(tail string) bool {
	last := strings.TrimRight(tail[strings.LastIndexByte(tail, '\n')+1:], " \t\r")
	if last == "" {
		return false
	}
	if strings.HasSuffix(last, ":") || strings.HasSuffix(last, "：") || strings.HasSuffix(last, "?") {
		return true
	}
	last = strings.ToLower(last)
	for _, suffix := range []string{"[y/n]", "(y/n)", "[yes/no]", "(yes/no)", "[y]", "[n]"} {
		if strings.HasSuffix(last, suffix) {
			return true
		}
	}
	return false
}

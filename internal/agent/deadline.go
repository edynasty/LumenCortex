package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// ErrRunDeadline is the cancellation cause of a run that reached Options.Deadline (ADR-0019 §2).
var ErrRunDeadline = errors.New("the run reached its deadline")

// Bounds of the default deadline reserve: a tenth of the run's budget, within these.
const (
	minDeadlineReserve = 30 * time.Second
	maxDeadlineReserve = 120 * time.Second
	// minAnswerMargin is the least time kept free of tool work before the deadline, for the reply that
	// follows the last tool result.
	minAnswerMargin = 10 * time.Second
	// A response may cross the command cutoff in flight. All foreground
	// commands already in that response share this one absolute window.
	crossingWindow = 5 * time.Second
)

// DeadlineReportBytes reserves the escaped deadline member added after tool execution.
const DeadlineReportBytes = 256

// jobWaitTool is the job tool whose time is waiting, not tool work.
const jobWaitTool = "job_wait"

// runClock is a run's time budget: the deadline, the reserve in which the model is asked to deliver, and
// where the time went. A zero deadline means none: every method is then a no-op.
//
// The deadline is anchored on the monotonic clock when the run starts, so the remaining time only ever
// decreases, whatever the wall clock does.
type runClock struct {
	deadline time.Time
	reserve  time.Duration
	// model is the time spent in model requests (retries and their backoff included), tools the time
	// spent executing tools other than job_wait, wait the time spent in job_wait.
	model, tools, wait time.Duration
	// Advice and the enforced margin draw from the same answered attempts.
	recent       [3]time.Duration
	closedMargin time.Duration // freeze the cutoff, not the samples used for advice
	finishUntil  time.Time
	// Each transition appends at most one row, never edits a prior message.
	riskNoticed, reserveNoticed bool
}

func newRunClock(deadline time.Time, reserve time.Duration, now time.Time) runClock {
	if deadline.IsZero() {
		return runClock{}
	}
	budget := deadline.Sub(now)
	if reserve <= 0 {
		reserve = clampDuration(budget/10, minDeadlineReserve, maxDeadlineReserve)
	}
	if budget > 0 && reserve > budget/2 {
		reserve = budget / 2
	}
	return runClock{deadline: now.Add(budget), reserve: reserve}
}

func (c *runClock) set() bool { return !c.deadline.IsZero() }

// Only a successful HTTP attempt sizes the reply margin. Retry/backoff is
// elapsed time, not evidence that a command was already in flight.
func (c *runClock) observeModel(now time.Time, total, request time.Duration) {
	c.model += total
	c.finishUntil = time.Time{}
	prior, limited := c.toolDeadline()
	if !limited || request <= 0 {
		return
	}
	if !now.Before(prior) {
		c.closedMargin = c.deadline.Sub(prior)
	}
	c.recent = [3]time.Duration{request, c.recent[0], c.recent[1]}
	until, _ := c.toolDeadline()
	if now.Before(until) || !now.Add(-request).Before(prior) {
		return
	}
	last := c.deadline.Add(-minAnswerMargin)
	if last.Sub(now) >= time.Second {
		c.finishUntil = now.Add(crossingWindow)
		if c.finishUntil.After(last) {
			c.finishUntil = last
		}
	}
}

// Only a foreground command returned by this attempt can use the crossing
// window. Waits, children, promotions and subsequent turns get no extension.
func (c *runClock) callDeadline(name string, args map[string]any, interactive bool) (time.Time, bool) {
	if !interactive && name == protocol.ToolBash && !c.finishUntil.IsZero() && args["yield_sec"] == nil && (args["mode"] == nil || args["mode"] == "foreground") {
		return c.finishUntil, true
	}
	return c.toolDeadline()
}

// clampDuration bounds d to [lo, hi]. (The package's tests declare their own min, so the builtins are
// not used here.)
func clampDuration(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

func (c *runClock) observeTool(name string, d time.Duration) {
	if name == jobWaitTool {
		c.wait += d
		return
	}
	c.tools += d
}

// The last three answered attempts protect against a single fast sample after
// a slowdown without letting an old queue stall consume the entire reserve.
func (c *runClock) recentPeak() time.Duration {
	return max(c.recent[0], c.recent[1], c.recent[2])
}

func (c *runClock) answerMargin() time.Duration {
	if c.closedMargin > 0 {
		return c.closedMargin
	}
	margin := clampDuration(c.recentPeak()*3/2, minAnswerMargin, c.reserve)
	if margin > c.reserve { // a reserve below minAnswerMargin wins
		margin = c.reserve
	}
	return margin
}

// toolDeadline is the time by which a tool call must be done, so that a reply still fits before the
// deadline. ok is false when the run has no deadline.
func (c *runClock) toolDeadline() (time.Time, bool) {
	if !c.set() {
		return time.Time{}, false
	}
	return c.deadline.Add(-c.answerMargin()), true
}

func (c *runClock) remaining(now time.Time) time.Duration {
	if left := c.deadline.Sub(now); left > 0 {
		return left
	}
	return 0
}

// deadlineReport is the "deadline" member a tool result carries.
type deadlineReport struct {
	RemainingSec int64 `json:"remainingSec"`
	ReserveSec   int64 `json:"reserveSec"`
	// UsedSec splits the run's elapsed time: model requests, tool execution, and waiting on jobs.
	UsedSec struct {
		Model int64 `json:"model"`
		Tools int64 `json:"tools"`
		Wait  int64 `json:"wait"`
	} `json:"usedSec"`
	// ToolWindowSec and LongStepRisk appear only when another slow request at
	// the recent risk threshold could exhaust tool time. They schedule nothing.
	ToolWindowSec *int64 `json:"toolWindowSec,omitempty"`
	LongStepRisk  bool   `json:"longStepRisk,omitempty"`
}

func seconds(d time.Duration) int64 { return int64(math.Floor(d.Seconds())) }

// longStepRisk is advisory. A comparable model round trip could consume the
// entire remaining command window, well before the fixed reserve is reached.
func (c *runClock) longStepRisk(left time.Duration) bool {
	peak := c.recentPeak()
	return peak > 0 && left <= c.answerMargin()+peak*3/2
}

// annotate adds the run's time report to a tool result's content: a "deadline" member when the content is
// a JSON object, a trailing runtime line otherwise. The result row is new to the transcript, so the cached
// prefix is untouched. Without a deadline the content is returned as it is.
func (c *runClock) annotate(content string, now time.Time) string {
	if !c.set() {
		return content
	}
	report := deadlineReport{RemainingSec: seconds(c.remaining(now)), ReserveSec: seconds(c.reserve)}
	report.UsedSec.Model, report.UsedSec.Tools, report.UsedSec.Wait = seconds(c.model), seconds(c.tools), seconds(c.wait)
	plain, _ := json.Marshal(report)
	raw := plain
	if left := c.remaining(now); c.longStepRisk(left) {
		toolWindow := max(0, seconds(left-c.answerMargin()))
		report.ToolWindowSec, report.LongStepRisk = &toolWindow, true
		raw, _ = json.Marshal(report)
	}
	trimmed := bytes.TrimSpace([]byte(content))
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid(trimmed) {
		if len(trimmed)+len(raw)+12 > maxPreservedToolErrorBytes {
			var obj map[string]json.RawMessage
			if json.Unmarshal(trimmed, &obj) == nil && isCommitDisplay(obj) {
				if raw = plain; len(trimmed)+len(raw)+12 > maxPreservedToolErrorBytes {
					return content // The receipt takes precedence over optional timing metadata.
				}
			}
		}
		body := bytes.TrimSpace(trimmed[:len(trimmed)-1])
		var b strings.Builder
		b.Grow(len(body) + len(raw) + 16)
		b.Write(body)
		if len(body) > 1 { // not "{": the object has members
			b.WriteByte(',')
		}
		b.WriteString(`"deadline":`)
		b.Write(raw)
		b.WriteByte('}')
		return b.String()
	}
	return content + "\n[runtime] deadline: " + string(raw)
}

// startNotice is the row a run with a deadline appends when it starts.
func (c *runClock) startNotice(now time.Time) protocol.Message {
	return protocol.Message{Role: "user", Origin: protocol.OriginDeadline, Content: fmt.Sprintf(
		"[runtime] This run has a deadline: about %d s from now (%s). Every tool result reports the time left in its \"deadline\" member, with the time used so far by model requests, tools and waiting. Commands are stopped before the deadline so that a final reply still fits, and the run is stopped at the deadline whether or not it has delivered. Get a working result in place early, measure an expensive experiment on a small sample before running it in full, and keep enough time to put the deliverable in place and check it.",
		seconds(c.remaining(now)), c.deadline.UTC().Format(time.RFC3339))}
}

// The reserve can be shorter than one model request. Give the model an
// actionable warning before crossing it, not just metadata on a tool result.
func (c *runClock) reserveNotice(now time.Time) (protocol.Message, bool) {
	if !c.set() || c.reserveNoticed {
		return protocol.Message{}, false
	}
	left := c.remaining(now)
	window := max(0, seconds(left-c.answerMargin()))
	msg := protocol.Message{Role: "user", Origin: protocol.OriginDeadline}
	if left > c.reserve {
		if c.riskNoticed || !c.longStepRisk(left) {
			return protocol.Message{}, false
		}
		c.riskNoticed = true
		msg.Content = fmt.Sprintf("[runtime] Delivery at risk: %d s left, %d s for commands and waits. A recent model request took %d s; another may exhaust that window. Put the working deliverable in place now, combining any essential quick check with that work. Skip optional investigation and report what remains unverified.", seconds(left), window, seconds(c.recentPeak()))
		return msg, true
	}
	c.reserveNoticed = true
	if window == 0 {
		msg.Content = fmt.Sprintf("[runtime] About %d s remain to deliver. No whole second remains for commands or job waits. Do not start them. Give a concise final answer now; state any missing or unchecked work.", seconds(left))
	} else {
		msg.Content = fmt.Sprintf("[runtime] About %d s remain to deliver, at most %d s for commands and waits. Finish the deliverable, run only an essential quick check, cancel unneeded jobs and report unfinished work.", seconds(left), window)
	}
	return msg, true
}

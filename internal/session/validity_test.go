package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only a file tool whose targets were read whole has a known effect; work still running has none yet.
func TestUnknownEffectAt(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 120e6, time.UTC)
	stamp, ms := at.Format(time.RFC3339Nano), at.UnixMilli()
	execution := func(outcome, coverage, post string) string {
		return `INSERT INTO derived_origins(session_id, kind, target_ref, source_kind, source_ref, origin_class, lineage_complete, execution_id, tool_name, args_digest, coverage, outcome, post_ref, created_at, updated_at)
			VALUES('s', 'execution', 'x', 'request', 'r', 'tool_execution', 0, 'ex', 'tool', 'sha256:` + strings.Repeat("0", 64) + `', '` + coverage + `', '` + outcome + `', '` + post + `', '` + stamp + `', '` + stamp + `')`
	}
	job := func(state, finished string) string {
		return `INSERT INTO jobs(job_id, kind, source, session_id, workspace, command, state, runner_id, runner_pid, created_at, finished_at)
			VALUES('j', 'shell', 'agent', 's', '/w', 'c', '` + state + `', 'r', 1, '2020-01-01T00:00:00Z', ` + finished + `)`
	}
	event := func(tool string) string {
		return `INSERT INTO runtime_events(id, session_id, run_id, sequence, type, event_json)
			VALUES('e', 's', 'r', 1, 'tool.end', '{"at":"` + stamp + `","data":{"name":"` + tool + `"}}')`
	}
	life := func(kind, data string) string {
		return `INSERT INTO runtime_events(id, session_id, run_id, sequence, type, event_json)
			VALUES('e', 's', 'r', 1, '` + kind + `', '{"at":"` + stamp + `","data":` + data + `}')`
	}
	for name, c := range map[string]struct {
		sql  string
		want int64
	}{
		"file write":             {execution("completed", "complete", "files:1:sha256:0;cm=proven"), 0},
		"unproven file write":    {execution("completed", "complete", "files:1:sha256:0;cm=unknown"), ms},
		"interrupted file write": {execution("outcome_unknown", "complete", "files:1:sha256:0"), ms},
		"partly read file write": {execution("completed", "partial", "files:1:sha256:0"), ms},
		"shell command":          {execution("completed", "complete", "ws:h:sha256:0"), ms},
		"open execution":         {execution("admitted", "unavailable", "x"), EffectsPending},
		"finished job":           {job("completed", "'"+stamp+"'"), ms},
		"running job":            {job("running", "NULL"), EffectsPending},
		"eval cell":              {event("eval"), ms},
		"denied eval":            {life("tool.end", `{"name":"eval","denied":true}`), 0},
		"swept job":              {life("job.state", `{"state":"completed"}`), ms},
		"live host cell":         {life("eval.execution_started", `{"sessionId":"py","cellId":"1"}`), EffectsPending},
		"timed out cell":         {life("eval.timeout", `{"sessionId":"py","cellId":"1"}`), ms},
		"live host shell":        {life("tool.start", `{"name":"shell"}`), EffectsPending},
		"denied during host shell": {life("tool.start", `{"name":"shell"}`) + `;
			INSERT INTO runtime_events(id, session_id, run_id, sequence, type, event_json)
			VALUES('d', 's', 'r', 2, 'tool.end', '{"at":"` + stamp + `","data":{"name":"shell","denied":true}}')`, EffectsPending},
		"read":          {event("read_file"), 0},
		"pruned events": {event("read_file") + `; INSERT INTO runtime_event_retention(session_id, pruned_through) VALUES('s', 7)`, ms},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Open(filepath.Join(t.TempDir(), "s.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.db.Exec(`INSERT INTO sessions(id, created_at, updated_at, status, goal, metadata_json) VALUES('s', 't', 't', 'created', 'g', '{}'), ('other', 't', 't', 'created', 'g', '{}')`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(c.sql); err != nil {
				t.Fatal(err)
			}
			if got, err := s.UnknownEffectAt(context.Background(), "s"); err != nil || got != c.want {
				t.Fatalf("at=%d err=%v, want %d", got, err, c.want)
			}
			if got, err := s.UnknownEffectAt(context.Background(), "other"); err != nil || got != 0 {
				t.Fatalf("another session: at=%d err=%v", got, err)
			}
		})
	}
}

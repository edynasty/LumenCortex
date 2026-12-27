package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// LightFact is a historical locator, not a claim or an instruction. From and
// Through are inclusive transcript coordinates. Links are join keys, never text
// to display; a check sequence is NOT a transcript sequence.
type LightFact struct {
	Kind, Ref, Outcome, Tool, Target string
	From, Through                    int64
	Files                            []LightFile
	Links                            []string
}

type LightFile struct{ Path, Blob string }

// LightWindow describes the rows actually hidden by this request. The same
// predicates apply when selecting pointers and in the admission transaction.
type LightWindow struct {
	FirstSeq                        int64
	FoldRevisions, Shaken, Withheld []int64
}

const lightRefPrefix = "v:lf:"

func isLightRef(ref string) bool {
	return strings.HasPrefix(ref, lightRefPrefix) || strings.HasPrefix(ref, "v:light:") || strings.HasPrefix(ref, "v:light-retired:")
}

// Rebuild the cited page under the admission lock. The digest binds the
// owner, reset generation, immutable source identity and exact typed evidence;
// no run-local cache, new graph edges or synthetic messages are necessary.
func admitLight(ctx context.Context, conn *sql.Conn, a RequestAdmission) error {
	var wanted map[string]bool
	cut := lightCut{id: a.SessionID, admission: true, reader: knowledge.Reader{ID: a.RunID},
		LightWindow: LightWindow{FirstSeq: *a.FirstSeq, FoldRevisions: a.FoldRevisions, Shaken: a.Shaken, Withheld: a.Withheld}}
	sourced := false
	for _, ref := range a.Refs {
		if rest, ok := strings.CutPrefix(ref, lightRefPrefix); ok {
			if wanted == nil {
				wanted = make(map[string]bool)
			}
			kind, rest, _ := strings.Cut(rest, ":")
			seq, _, _ := strings.Cut(rest, ":")
			through, err := strconv.ParseInt(seq, 10, 64)
			if err != nil || through < 0 || through > *a.LastSeq {
				return ErrValidityChanged
			}
			cut.last = max(cut.last, through)
			cut.nodes = cut.nodes || kind == "node"
			wanted[ref], sourced = true, true
		} else if strings.HasPrefix(ref, "v:light:") {
			if !sourced {
				return ErrValidityChanged
			}
			sourced = false
		} else if strings.HasPrefix(ref, "v:after:") || strings.HasPrefix(ref, "v:light-retired:") {
			sourced = false
		}
	}
	if wanted == nil {
		return nil
	}
	if err := cut.read(ctx, conn); err != nil {
		return err
	}
	for _, f := range cut.facts {
		delete(wanted, f.Ref)
	}
	if len(wanted) != 0 {
		return ErrValidityChanged
	}
	return nil
}

// LightFacts reads one snapshot. The caller supplies actual shaken receipt
// sequences, not just the shake frontier (short or protected receipts survive).
// No transcript JSON, display column, anchor text or node body is selected.
func (s *Store) LightFacts(ctx context.Context, id string, w LightWindow, reader knowledge.Reader) ([]LightFact, int64, error) {
	cut := lightCut{id: id, LightWindow: w, last: w.FirstSeq - 1,
		reader: reader, nodes: reader.SessionID != "" && reader.SessionID == id}
	if len(w.Shaken) != 0 {
		cut.last = max(cut.last, w.Shaken[len(w.Shaken)-1])
	}
	if err := s.readCognition(ctx, func(conn *sql.Conn) error { return cut.read(ctx, conn) }); err != nil {
		return nil, 0, err
	}
	return cut.facts, cut.fence, nil
}

type lightCut struct {
	LightWindow
	id                        string
	last, floor, reset, fence int64
	reader                    knowledge.Reader
	nodes, admission          bool
	folds                     []lightFold
	facts                     []LightFact
}

type lightFold struct {
	LightFact
	revision, covered int64
	safe              bool
}

func (c *lightCut) add(f LightFact, identity any) {
	raw, _ := json.Marshal([]any{c.id, c.reset, identity, f})
	sum := sha256.Sum256(raw)
	f.Ref = fmt.Sprintf("%s%s:%d:%x", lightRefPrefix, f.Kind, f.Through, sum[:16])
	c.facts = append(c.facts, f)
}

func (c *lightCut) read(ctx context.Context, conn *sql.Conn) error {
	// Unlike a compact/shake, a reset forbids recall. A pruned marked reset
	// uses the current durable floor. Before Format 35 a reset left no mark:
	// treat the first state after the last history gap as a possible reset.
	// The pinned run baseline can survive below that gap, even at version 1.
	var blocked bool
	err := conn.QueryRowContext(ctx, `WITH generation AS (SELECT coalesce(max(revision),0) AS rev
		FROM session_context_marks WHERE session_id=?1 AND kind='reset')
		SELECT coalesce((SELECT max(id) FROM source_fences),0),rev,
		coalesce((SELECT coalesce(json_extract(t.json,'$.windowStartSeq'),-1) FROM task_states t
			WHERE t.session_id=?1 AND (
				(t.reason='context_reset' AND (rev=0 OR 'reset:'||t.version=
					(SELECT cause FROM session_context_marks WHERE session_id=?1 AND revision=rev)))
				OR (rev=0 AND t.version>1 AND (SELECT context_base_version FROM sessions WHERE id=?1)>0
					AND NOT EXISTS (SELECT 1 FROM task_states prev WHERE prev.session_id=?1 AND prev.version=t.version-1)))
			ORDER BY version DESC LIMIT 1),
			CASE WHEN rev=0 THEN 0 ELSE (SELECT json_extract(json,'$.windowStartSeq') FROM task_states
				WHERE session_id=?1 ORDER BY version DESC LIMIT 1) END,-1),
		EXISTS (SELECT 1 FROM source_fences WHERE (scope_kind IN ('session','privacy') AND scope_ref=?1)
			OR (scope_kind='source' AND scope_ref='session:'||?1))
		OR EXISTS (SELECT 1 FROM derived_origins d LEFT JOIN sessions i ON i.id=d.source_ref
			WHERE d.session_id=?1 AND d.source_kind='session' AND (i.id IS NULL OR `+contextInputFenced+`))
		FROM generation`, c.id).Scan(&c.fence, &c.reset, &c.floor, &blocked)
	if err != nil || blocked || c.floor < 0 {
		return err
	}
	if err := c.readFolds(ctx, conn); err != nil || c.last < c.floor {
		return err
	}
	groups, ids, err := c.groups(ctx, conn)
	if err != nil || len(groups) == 0 {
		return err
	}
	raw, _ := json.Marshal(ids)
	if err = c.executions(ctx, conn, groups, string(raw)); err != nil {
		return err
	}
	if err = c.checks(ctx, conn, groups, string(raw)); err != nil {
		return err
	}
	for _, m := range c.folds {
		if m.safe && m.covered == m.Through-m.From+1 {
			c.add(m.LightFact, m.revision)
		}
	}
	if c.nodes {
		return c.graph(ctx, conn, groups)
	}
	return nil
}

func (c *lightCut) hidden(from, through int64) bool {
	i, _ := slices.BinarySearch(c.Withheld, from)
	return i < len(c.Withheld) && c.Withheld[i] <= through
}

// Keep unsafe intervals as barriers even behind a physical cut. In particular
// a withdrawal must not turn a folded file edge back into an individual hit.
func (c *lightCut) readFolds(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `SELECT m.revision,m.from_seq,m.through_seq,m.outcome,
		CASE WHEN NOT (`+contextUnsafe+`) AND m.witness_json->>'$.from'=m.from_seq
			AND m.witness_json->>'$.through'=m.through_seq AND m.witness_json->>'$.outcome'=m.outcome
			AND NOT EXISTS (SELECT 1 FROM json_each(m.witness_json,'$.witnesses') w WHERE NOT EXISTS (
				SELECT 1 FROM derived_origins x JOIN request_envelopes r ON r.request_id=x.source_ref
				WHERE x.execution_id=w.value->>'$.executionId' AND x.session_id=?1 AND r.session_id=?1
				AND x.kind='execution' AND x.source_kind='request' AND x.outcome='completed'
				AND r.answered_seq=w.value->>'$.answeredSeq' AND r.answered_seq BETWEEN m.from_seq AND m.through_seq))
			THEN json_object('files',m.witness_json->'$.residueAtClose.files','links',
				(SELECT json_group_array('execution:'||(w.value->>'$.executionId'))
				 FROM json_each(m.witness_json,'$.witnesses') w WHERE w.type='object')) END
		FROM session_context_marks m WHERE m.session_id=?1 AND m.revision>?2 AND (m.kind='fold' OR m.withdrawn_kind='fold')
		ORDER BY m.through_seq DESC LIMIT 65`, c.id, c.reset)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m lightFold
		var metadata sql.NullString
		if err := rows.Scan(&m.revision, &m.From, &m.Through, &m.Outcome, &metadata); err != nil {
			return err
		}
		if len(c.folds) == 64 {
			c.floor = max(c.floor, m.Through+1)
			break
		}
		m.Kind = "fold"
		m.safe = metadata.Valid && m.From >= c.floor && !c.hidden(m.From, m.Through) &&
			(m.Through < c.FirstSeq || m.From >= c.FirstSeq && slices.Contains(c.FoldRevisions, m.revision)) &&
			json.Unmarshal([]byte(metadata.String), &m.LightFact) == nil && len(m.Files) <= MaxEdgesPerCommit && len(m.Links) <= 8
		c.folds = append(c.folds, m)
		if m.safe && (!c.admission || m.From <= c.last) {
			c.last = max(c.last, m.Through)
		}
	}
	return rows.Err()
}

type lightGroup struct {
	from, through int64
	run           string
	fold          *lightFold
}

// Require one positive step outcome per physical receipt, including local
// tools without execution rows. A crash before AppendStep, an old omitted
// refusal, or any failed sibling disqualifies the entire exchange.
const lightGroupsSQL = `WITH recent AS MATERIALIZED (
		SELECT r.request_id,r.run_id,r.step,r.answered_seq AS start,r.lineage_complete,
			coalesce((SELECT min(seq)-1 FROM session_messages WHERE session_id=?1 AND seq>r.answered_seq AND role<>'tool'),
				(SELECT max(seq) FROM session_messages WHERE session_id=?1)) AS stop
		FROM request_envelopes r JOIN session_messages m ON m.session_id=?1 AND m.seq=r.answered_seq AND m.role='assistant'
		WHERE r.session_id=?1 AND r.state='answered' AND r.purpose='main' AND r.answered_seq BETWEEN ?2 AND ?3
		ORDER BY r.rowid DESC LIMIT 128)
		SELECT request_id,coalesce(run_id,''),start,stop,lineage_complete AND
		EXISTS (SELECT 1 FROM agent_steps s WHERE s.session_id=?1 AND s.step=recent.step
			AND s.json->>'$.projection.requestId'=recent.request_id
			AND coalesce(json_array_length(s.json,'$.toolCalls'),0)=stop-start
			AND NOT EXISTS (SELECT 1 FROM json_each(s.json,'$.toolCalls') t
				WHERE t.value->>'$.ok' IS NOT 1 OR t.value->>'$.denied'=1))
		AND NOT EXISTS (SELECT 1 FROM source_fences f WHERE f.scope_kind='source' AND
			(f.scope_ref='request:'||request_id OR EXISTS (SELECT 1 FROM session_messages t
			 WHERE t.session_id=?1 AND t.seq BETWEEN start AND stop AND f.scope_ref='message:'||?1||':'||t.seq)))
		AND NOT EXISTS (SELECT 1 FROM derived_origins d WHERE d.session_id=?1 AND d.source_kind='request'
			AND d.source_ref=request_id AND (d.lineage_complete=0 OR d.support_status='invalidated'
			OR (d.kind='execution' AND (d.outcome<>'completed' OR d.coverage IS NOT 'complete' OR d.run_id IS NOT recent.run_id))
			OR EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref=d.kind||':'||d.target_ref)
			OR (d.kind='execution' AND EXISTS (SELECT 1 FROM derived_origins e WHERE e.session_id=?1
				AND e.execution_id=d.execution_id AND (e.lineage_complete=0 OR e.support_status='invalidated'
				OR EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
				(e.source_kind||':'||e.source_ref,e.kind||':'||e.target_ref)))))))
		AS safe FROM recent`

// LightTarget contains only post-hook dispatch locators, never a result body.
type LightTarget struct{ Tool, Path, Symbol string }

// LightFocus restores one visible exchange after restart. Use the same
// settlement and fence predicates as historical evidence, not tool text.
func (s *Store) LightFocus(ctx context.Context, id string, from, through int64) ([]LightTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.value->>'$.name',
		coalesce(p.value->>'$.path',t.value->>'$.args.path',''),coalesce(t.value->>'$.args.symbol','')
		FROM (`+lightGroupsSQL+`) g JOIN request_envelopes r ON r.request_id=g.request_id
		JOIN agent_steps a ON a.session_id=?1 AND a.step=r.step JOIN json_each(a.json,'$.toolCalls') t
		LEFT JOIN json_each(t.value,'$.args.patches') p ON t.value->>'$.name'='apply_patch' AND p.type='object'
		WHERE g.safe AND g.start=?2 AND g.stop=?3 AND t.value->>'$.name' IS NOT NULL
		ORDER BY t.key,p.key LIMIT 32`, id, from, through)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []LightTarget
	for rows.Next() {
		var target LightTarget
		if err := rows.Scan(&target.Tool, &target.Path, &target.Symbol); err != nil {
			return nil, err
		}
		if target.Path != "" || target.Symbol != "" {
			targets = append(targets, target)
		}
	}
	return targets, rows.Err()
}

func (c *lightCut) groups(ctx context.Context, conn *sql.Conn) (map[string]lightGroup, []string, error) {
	rows, err := conn.QueryContext(ctx, lightGroupsSQL+` ORDER BY start DESC`, c.id, c.floor, c.last)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	groups := make(map[string]lightGroup)
	var ids []string
	for rows.Next() {
		var g lightGroup
		var id string
		var safe bool
		if err := rows.Scan(&id, &g.run, &g.from, &g.through, &safe); err != nil {
			return nil, nil, err
		}
		if !safe || g.through > c.last || c.hidden(g.from, g.through) {
			continue
		}
		for i := range c.folds {
			m := &c.folds[i]
			if g.from <= m.Through && g.through >= m.From {
				g.fold = m
				safe = m.safe && g.from >= m.From && g.through <= m.Through
				break
			}
		}
		if !safe {
			continue
		}
		if g.fold != nil {
			g.fold.covered += g.through - g.from + 1
		} else if g.through >= c.FirstSeq {
			i, _ := slices.BinarySearch(c.Shaken, g.from+1)
			j, _ := slices.BinarySearch(c.Shaken, g.through+1)
			if i == j || int64(j-i) != g.through-g.from {
				continue
			}
		}
		groups[id] = g
		ids = append(ids, id)
	}
	// An incomplete exchange or a page boundary must not admit the other
	// members of the same certificate independently.
	ids = slices.DeleteFunc(ids, func(id string) bool {
		m := groups[id].fold
		if m != nil && m.covered != m.Through-m.From+1 {
			delete(groups, id)
			return true
		}
		return false
	})
	return groups, ids, rows.Err()
}

func (c *lightCut) executions(ctx context.Context, conn *sql.Conn, groups map[string]lightGroup, ids string) error {
	rows, err := conn.QueryContext(ctx, `SELECT x.source_ref,x.execution_id,x.tool_name,coalesce(s.json->>'$.workUnit.id',''),
		(SELECT json_group_array(f.target_ref ORDER BY f.id) FROM derived_origins f
		 WHERE f.session_id=?1 AND f.execution_id=x.execution_id AND f.kind='file')
		FROM json_each(?2) k JOIN derived_origins x ON x.source_kind='request' AND x.source_ref=k.value
		JOIN request_envelopes q ON q.request_id=x.source_ref AND q.session_id=?1
		LEFT JOIN agent_steps s ON s.session_id=?1 AND s.step=q.step AND s.json->>'$.projection.requestId'=q.request_id
		WHERE x.session_id=?1 AND x.kind='execution' AND x.outcome='completed' AND x.tool_name<>'probe'
		ORDER BY k.key,x.id LIMIT 128`, c.id, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var request, execution, unit, raw string
		f := LightFact{Kind: "execution", Outcome: "completed"}
		if err := rows.Scan(&request, &execution, &f.Tool, &unit, &raw); err != nil {
			return err
		}
		g := groups[request]
		if g.through == g.from {
			continue
		}
		f.From, f.Through, f.Links = g.from, g.through, []string{"execution:" + execution}
		if idRE.MatchString(unit) {
			f.Links = append(f.Links, "unit:"+unit)
		}
		var refs []string
		if err := json.Unmarshal([]byte(raw), &refs); err != nil {
			return err
		}
		for _, ref := range refs {
			if at := strings.LastIndexByte(ref, '@'); at > 0 && at < len(ref)-1 && knowledge.CleanPath(ref[:at]) {
				f.Files = append(f.Files, LightFile{ref[:at], ref[at+1:]})
			}
		}
		if len(f.Files) == len(refs) && len(refs) <= MaxEdgesPerCommit && idRE.MatchString(f.Tool) {
			c.add(f, execution)
		}
	}
	return rows.Err()
}

// Bind a result through the step's exact projection and task-state version,
// not by timestamp, unit name alone, or by comparing two unrelated counters.
func (c *lightCut) checks(ctx context.Context, conn *sql.Conn, groups map[string]lightGroup, ids string) error {
	rows, err := conn.QueryContext(ctx, `SELECT DISTINCT q.request_id,r.seq,r.check_id,u.key
		FROM json_each(?2) k JOIN request_envelopes q ON q.request_id=k.value AND q.session_id=?1
		JOIN agent_steps s ON s.session_id=?1 AND s.step=q.step AND s.json->>'$.projection.requestId'=q.request_id
		JOIN task_states t ON t.session_id=?1 AND t.version=s.json->>'$.taskStateVersion' AND t.reason='tool:work_unit_update'
		LEFT JOIN task_states prev ON prev.session_id=?1 AND prev.version=t.version-1
		JOIN json_each(t.json,'$.workUnits.items') u JOIN json_each(u.value,'$.checkResults') v
		JOIN eval_results r ON r.session_id=?1 AND r.seq=v.value->>'$.seq' AND r.check_id=v.value->>'$.check'
		WHERE u.value->>'$.status'='completed' AND v.value->>'$.status'='passed' AND r.status='passed' AND `+qualifiedEvalSQL+`
		AND (r.work_unit_id IS NULL OR r.work_unit_id=u.key)
		AND (t.version=1 OR prev.version IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM json_each(prev.json,'$.workUnits.items') old WHERE old.key=u.key
			AND (old.value->>'$.status'='completed' OR EXISTS (SELECT 1 FROM json_each(old.value,'$.checkResults') e
				WHERE e.value->>'$.check'=r.check_id AND e.value->>'$.seq'=r.seq)))
		AND EXISTS (SELECT 1 FROM derived_origins d WHERE d.session_id=?1 AND d.source_kind='request'
			AND d.source_ref=q.request_id AND d.kind='message' AND instr(d.target_ref,'ts:unit:'||u.key||'@sha256:')=1)
		AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
			('check:'||r.check_id,'check:'||r.check_id||'@eval:'||r.seq))
		ORDER BY q.answered_seq DESC,r.seq DESC,u.key LIMIT 64`, c.id, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var request, check, unit string
		var seq int64
		if err := rows.Scan(&request, &seq, &check, &unit); err != nil {
			return err
		}
		g := groups[request]
		if g.through > g.from && idRE.MatchString(check) && idRE.MatchString(unit) {
			c.add(LightFact{Kind: "check", Outcome: "passed", Target: check, From: g.from, Through: g.through,
				Links: []string{"check:" + check, "unit:" + unit, "ts:unit:" + unit}}, seq)
		}
	}
	return rows.Err()
}

// A native SourceRef pins a run, not a transcript row. Require every answered
// exchange of that run to be on this evicted page. Only direct, local leaves
// are eligible: no dependencies, aliases, foreign evidence or Experience use.
// An assertion can select an observed path but can never supply one.
func (c *lightCut) graph(ctx context.Context, conn *sql.Conn, groups map[string]lightGroup) error {
	if on, err := runCognitionAllowed(ctx, conn, c.id); err != nil || !on {
		return err
	}
	rows, err := conn.QueryContext(ctx, `SELECT n.id,n.version,n.json->>'$.scope',n.json->>'$.times',
		n.json->>'$.sources[0].runId',n.json->>'$.assertion.target',
		CASE WHEN n.json->>'$.assertion.kind'='symbol_signature' THEN n.json->>'$.assertion.key' ELSE '' END,
		(SELECT count(*) FROM request_envelopes q WHERE q.session_id=?1 AND q.purpose='main'
			AND q.state='answered' AND q.run_id=n.json->>'$.sources[0].runId')
		FROM cognition_nodes n WHERE n.session_id=?1 AND n.kind<>'experience' AND n.json->>'$.status'='active'
		AND n.version=(SELECT max(version) FROM cognition_nodes WHERE id=n.id)
		AND json_array_length(n.json,'$.sources')=1 AND n.json->>'$.sources[0].kind'='session'
		AND n.json->>'$.sources[0].sessionId'=?1 AND n.json->>'$.sources[0].id'=?1
		AND n.json->>'$.sources[0].runId'<>'' AND n.json->>'$.sources[0].provenance'='runtime'
		AND n.json->>'$.assertion.target' IS NOT NULL AND n.json->>'$.memory.canonical' IS NULL
		AND coalesce(json_array_length(n.json,'$.dependencies'),0)=0 AND coalesce(json_array_length(n.json,'$.evidence'),0)=0
		AND NOT EXISTS (SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN
			('artifact:cognition:'||n.id,'artifact:cognition:'||n.id||'@'||n.version))
		ORDER BY n.rowid DESC LIMIT 32`, c.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	at := time.Now()
	for rows.Next() {
		var id, run, target, symbol string
		var scope, times []byte
		var version int64
		var count int
		if err := rows.Scan(&id, &version, &scope, &times, &run, &target, &symbol, &count); err != nil {
			return err
		}
		var visibility knowledge.Scope
		var lifetime knowledge.Times
		if json.Unmarshal(scope, &visibility) != nil || visibility.Kind == knowledge.ScopeGlobal ||
			(visibility.Kind == knowledge.ScopeReader && visibility.ReaderID != c.reader.ID) ||
			(!c.admission && !visibility.VisibleTo(c.reader)) ||
			json.Unmarshal(times, &lifetime) != nil || lifetime.TimeState(at) != "" || !idRE.MatchString(id) {
			continue
		}
		f := LightFact{Kind: "node", Outcome: "active", From: c.last, Links: []string{"node:" + id}}
		for _, g := range groups {
			if g.run == run {
				count--
				f.From, f.Through = min(f.From, g.from), max(f.Through, g.through)
			}
		}
		if count != 0 || f.Through < f.From || c.hidden(f.From, f.Through) {
			continue
		}
		for _, x := range c.facts {
			if x.Kind != "execution" || x.From < f.From || x.Through > f.Through {
				continue
			}
			i := slices.IndexFunc(x.Files, func(file LightFile) bool { return file.Path == target })
			if i >= 0 {
				f.Files, f.Links = x.Files[i:i+1], append(f.Links, x.Links[0])
				if idRE.MatchString(symbol) {
					f.Links = append(f.Links, "symbol:"+symbol)
				}
				c.add(f, knowledge.NodeRef{ID: id, Version: version})
				break
			}
		}
	}
	return rows.Err()
}

package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// RevokeAttachment materializes the transitive cut once under the writer
// lock. Existing history, fold, answer and export readers see the same
// request/message fences, even though a vision request has no answer row.
func (s *Store) RevokeAttachment(ctx context.Context, ref, reason string) (Revocation, error) {
	var rev Revocation
	id, seq, index, _, err := splitAttachment(ref)
	if err != nil || len(reason) > 200 || strings.TrimSpace(reason) == "" {
		return rev, ErrInvalid
	}
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		var prior string
		err := c.QueryRowContext(ctx, `SELECT tombstone_json FROM source_fences WHERE scope_kind='source' AND scope_ref='attachment:'||?`, ref).Scan(&prior)
		if err == nil {
			return json.Unmarshal([]byte(prior), &rev)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var call string
		if err = c.QueryRowContext(ctx, `SELECT coalesce(json->>'$.tool_call_id','') FROM session_messages WHERE session_id=? AND seq=?`, id, seq).Scan(&call); err != nil {
			return err
		}
		if err = checkImageSource(ctx, c, AttachmentProof{Ref: ref, ToolCallID: call}, ""); err != nil {
			return err
		}
		at := now()
		rev = Revocation{Source: ref, Reason: reason, At: parseTime(at), Sessions: []string{id}, SessionCount: 1}
		if err = c.QueryRowContext(ctx, `SELECT coalesce(max(epoch),0)+1 FROM source_fences`).Scan(&rev.Epoch); err != nil {
			return err
		}
		// Follow direct projections as well as caption consumers. History splices
		// can start before first_seq; do not propagate across unrelated sessions.
		_, err = c.ExecContext(ctx, `WITH RECURSIVE affected(key) AS (
 VALUES('attachment:'||?1)
 UNION SELECT 'request:'||r.request_id FROM request_envelopes r,json_each(r.refs_json) j WHERE r.session_id=?2 AND r.state<>'failed' AND j.value=?3
 UNION SELECT CASE WHEN d.origin_class='attachment_projection' THEN 'request:'||substr(d.target_ref,6) WHEN d.kind='message' AND d.target_ref NOT GLOB '*[^0-9]*' THEN 'message:'||d.session_id||':'||d.target_ref ELSE d.kind||':'||d.target_ref END FROM affected a JOIN derived_origins d ON d.source_kind||':'||d.source_ref=a.key WHERE d.session_id=?2
 UNION SELECT 'request:'||r.request_id FROM affected a JOIN request_envelopes r JOIN json_each(r.refs_json) j WHERE r.session_id=?2 AND r.state<>'failed' AND a.key='artifact:sha256:'||substr(j.value,9) AND j.value GLOB 'caption:*'
 UNION SELECT 'message:'||?2||':'||r.answered_seq FROM affected a JOIN request_envelopes r ON a.key='request:'||r.request_id WHERE r.session_id=?2 AND r.answered_seq IS NOT NULL
 UNION SELECT 'request:'||r.request_id FROM affected a JOIN session_messages m ON a.key='message:'||?2||':'||m.seq JOIN request_envelopes r ON r.session_id=m.session_id WHERE m.session_id=?2 AND r.state<>'failed' AND (m.seq BETWEEN r.first_seq AND r.last_seq OR (m.seq<r.first_seq AND EXISTS(SELECT 1 FROM json_each(r.refs_json) h WHERE h.value GLOB 'v:history:*' AND CAST(substr(h.value,11) AS INTEGER)<=m.seq)))
 ) INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at) SELECT 'source',key,?4,?5,'active',?6,?6 FROM affected`, ref, id, "att:"+sha256SumHex(ref), rev.Epoch, reason, at)
		if err != nil {
			return err
		}
		rows, err := c.QueryContext(ctx, `SELECT request_id,r.state FROM request_envelopes r JOIN source_fences f ON f.scope_ref='request:'||request_id AND f.epoch=?`, rev.Epoch)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rid, state string
			if err = rows.Scan(&rid, &state); err != nil {
				return err
			}
			switch state {
			case "answered":
				rev.Answered++
			case "admitted":
				rev.InFlightCount++
				rev.InFlight = appendCapped(rev.InFlight, rid)
			case "unknown":
				rev.UnknownCount++
				rev.Unknown = appendCapped(rev.Unknown, rid)
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if call == "" {
			if _, err = c.ExecContext(ctx, `UPDATE session_messages SET json=json_set(json,?,json('{}')) WHERE session_id=? AND seq=?`, fmt.Sprintf("$.images[%d]", index), id, seq); err != nil {
				return err
			}
		}
		// Retain identities/positions, not withdrawn bodies or display caches.
		for _, stmt := range []string{
			`DELETE FROM artifacts WHERE session_id=?1 AND kind='vision_caption' AND EXISTS(SELECT 1 FROM source_fences WHERE epoch=?2 AND scope_ref='artifact:'||hash)`,
			`UPDATE session_messages SET reasoning_text='',json=json_set(json,'$.content','[withdrawn]') WHERE session_id=?1 AND EXISTS(SELECT 1 FROM source_fences WHERE epoch=?2 AND scope_ref='message:'||?1||':'||seq)`,
			`UPDATE sessions SET final=NULL WHERE id=?1 AND EXISTS(SELECT 1 FROM source_fences WHERE epoch=?2 AND scope_ref='message:'||?1||':'||(SELECT max(seq) FROM session_messages WHERE session_id=?1 AND role='assistant'))`,
		} {
			if _, err = c.ExecContext(ctx, stmt, id, rev.Epoch); err != nil {
				return err
			}
		}
		report, _ := json.Marshal(rev)
		return updateOne(ctx, c, `UPDATE source_fences SET tombstone_json=? WHERE epoch=? AND scope_ref='attachment:'||?`, []any{string(report), rev.Epoch, ref})
	})
	return rev, err
}

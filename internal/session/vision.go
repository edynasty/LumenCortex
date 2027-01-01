package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/protocol"
)

// Ref identifies the physical row and image position, never just its pixels.
type AttachmentProof struct{ Ref, Caption, ToolCallID string }
type visionCaption struct {
	Ref     string `json:"attachment_ref"`
	Request string `json:"request_id"`
	Text    string `json:"text"`
}

func ImageDigest(img protocol.Image) (string, error) {
	h := sha256.New()
	n, err := io.Copy(h, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(img.Data)))
	if err != nil || n < 1 || n > protocol.MaxImageBytes {
		return "", ErrInvalid
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func AttachmentRef(id string, seq int64, index int, digest string) string {
	return fmt.Sprintf("%s:%d:%d:%s", id, seq, index, digest)
}
func splitAttachment(ref string) (id string, seq int64, index int, digest string, err error) {
	tail := ref
	var fields [3]string
	for i := range fields {
		n := strings.LastIndexByte(tail, ':')
		if n < 1 {
			err = ErrInvalid
			return
		}
		fields[i], tail = tail[n+1:], tail[:n]
	}
	id, digest = tail, fields[0]
	seq, _ = strconv.ParseInt(fields[2], 10, 64)
	index, _ = strconv.Atoi(fields[1])
	if !idRE.MatchString(id) || seq < 0 || index < 0 || index >= protocol.MaxImages || !digestRE.MatchString("sha256:"+digest) || ref != AttachmentRef(id, seq, index, digest) {
		err = ErrInvalid
	}
	return
}
func (p AttachmentProof) key() string {
	if p.Caption != "" {
		return "caption:" + strings.TrimPrefix(p.Caption, "sha256:")
	}
	return "att:" + sha256SumHex(p.Ref)
}
func addAttachmentRefs(a *RequestAdmission) error {
	if len(a.Attachments) == 0 || len(a.Attachments)+len(a.Refs) > MaxEnvelopeRefs || !a.LineageComplete || a.FirstSeq == nil {
		return ErrRunAdmission
	}
	switch a.Purpose {
	case PurposeVision:
		if len(a.Attachments) != 1 || a.Attachments[0].Caption != "" || *a.FirstSeq != *a.LastSeq || a.VisionRemaining < 1 || a.VisionRemaining > protocol.MaxImages || a.VisionOwner.SessionID != a.SessionID || a.VisionOwner.RunID != a.RunID || a.RunID == "" {
			return ErrRunAdmission
		}
	case PurposeMain:
		if a.VisionRemaining != 0 {
			return ErrRunAdmission
		}
	default:
		return ErrRunAdmission
	}
	refs := make([]string, len(a.Refs), len(a.Refs)+len(a.Attachments))
	copy(refs, a.Refs)
	for _, p := range a.Attachments {
		id, seq, _, _, err := splitAttachment(p.Ref)
		if err != nil || id != a.SessionID || seq < *a.FirstSeq || seq > *a.LastSeq || p.Caption != "" && !digestRE.MatchString(p.Caption) {
			return ErrRunAdmission
		}
		refs = append(refs, p.key())
	}
	a.Refs = refs
	return nil
}
func freezeToolImages(ctx context.Context, c *sql.Conn, v ToolCommit, seq int64) error {
	call := protocol.ToolCall{ID: v.Message.ToolCallID, Name: v.Message.Name}
	if !call.CanReturnImages() || len(v.Message.Images) != 0 || len(v.ToolImageDigests) > protocol.MaxImages || v.OK == nil || !*v.OK || v.RunID == "" {
		return ErrInvalid
	}
	for _, d := range v.ToolImageDigests {
		if !digestRE.MatchString("sha256:" + d) {
			return ErrInvalid
		}
	}
	// Local reads need not have a mutation execution. In either case the
	// authoritative call is the just-answered assistant in this Run.
	var request string
	err := c.QueryRowContext(ctx, `SELECT r.request_id FROM request_envelopes r JOIN session_messages m ON m.session_id=r.session_id AND m.seq=r.answered_seq JOIN json_each(m.json,'$.tool_calls') t
 WHERE r.session_id=? AND r.run_id=? AND r.state='answered' AND r.purpose='main' AND t.value->>'$.id'=? AND t.value->>'$.name'=?
 AND m.seq=(SELECT max(seq) FROM session_messages WHERE session_id=r.session_id AND role='assistant' AND seq<?)`, v.SessionID, v.RunID, call.ID, call.Name, seq).Scan(&request)
	if err != nil {
		return ErrRunAdmission
	}
	raw, _ := json.Marshal(v.ToolImageDigests)
	if err = updateOne(ctx, c, `UPDATE session_messages SET tool_image_digests=? WHERE session_id=? AND seq=? AND role='tool'`, []any{string(raw), v.SessionID, seq}); err != nil {
		return err
	}
	return imageEdge(ctx, c, v.SessionID, v.RunID, "message", strconv.FormatInt(seq, 10), SourceRequest, request, "tool_image")
}
func imageEdge(ctx context.Context, c *sql.Conn, id, run, kind, target, source, ref, class string) error {
	at := now()
	_, err := c.ExecContext(ctx, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,lineage_complete,created_at,updated_at) VALUES(?,?,?,?,?,?,?,1,?,?)`, id, nullString(run), kind, target, source, ref, class, at, at)
	return err
}
func recordAttachmentUse(ctx context.Context, c *sql.Conn, a RequestAdmission, p AttachmentProof) error {
	k, v := SourceAttachment, p.Ref
	if p.Caption != "" {
		k, v = "artifact", p.Caption
	}
	at := now()
	_, err := c.ExecContext(ctx, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,derived_from,lineage_complete,created_at,updated_at) VALUES(?,?,'artifact',?,?,?,'attachment_projection',?,1,?,?)`, a.SessionID, nullString(a.RunID), "view:"+a.RequestID, k, v, p.key(), at, at)
	return err
}

// Alias r is a selected, answered main envelope. Materialized fences cover
// descendants; the live proof check also rejects a lost edge or a fence
// observed before cleanup. No attachment reference means no extra lineage.
const invalidImageProof = `(instr(r.refs_json,'"att:')>0 OR instr(r.refs_json,'"caption:')>0) AND EXISTS(
 SELECT 1 FROM json_each(r.refs_json) j WHERE (j.value GLOB 'att:*' OR j.value GLOB 'caption:*') AND NOT EXISTS(
 SELECT 1 FROM derived_origins p WHERE p.session_id=r.session_id AND p.kind='artifact' AND p.target_ref='view:'||r.request_id AND p.origin_class='attachment_projection' AND p.derived_from=j.value AND p.lineage_complete=1
 AND ((p.source_kind='attachment' AND j.value GLOB 'att:*' AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref='attachment:'||p.source_ref)) OR
 (p.source_kind='artifact' AND p.source_ref='sha256:'||substr(j.value,9) AND EXISTS(
 SELECT 1 FROM artifacts a JOIN derived_origins d ON d.session_id=a.session_id AND d.kind='artifact' AND d.target_ref=a.hash AND d.source_kind='attachment' AND d.origin_class='vision_caption' AND d.lineage_complete=1
 JOIN derived_origins o ON o.session_id=a.session_id AND o.kind='artifact' AND o.target_ref=a.hash AND o.source_kind='request' AND o.origin_class='vision_caption' AND o.lineage_complete=1
 JOIN request_envelopes v ON v.session_id=a.session_id AND v.request_id=o.source_ref AND v.state='answered' AND v.purpose='vision' AND v.lineage_complete=1
 WHERE a.session_id=r.session_id AND a.hash=p.source_ref AND a.kind='vision_caption' AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN ('attachment:'||d.source_ref,'request:'||o.source_ref,'artifact:'||a.hash)))))))`

func checkImageSource(ctx context.Context, q rowQuerier, p AttachmentProof, run string) error {
	id, seq, index, digest, err := splitAttachment(p.Ref)
	if err != nil {
		return err
	}
	var raw string
	var frozen sql.NullString
	var denied bool
	err = q.QueryRowContext(ctx, `SELECT json,tool_image_digests,EXISTS(SELECT 1 FROM source_fences WHERE (scope_kind IN ('session','privacy') AND scope_ref=?1) OR (scope_kind='source' AND scope_ref IN ('attachment:'||?3,'message:'||?1||':'||?2))) FROM session_messages WHERE session_id=?1 AND seq=?2`, id, seq, p.Ref).Scan(&raw, &frozen, &denied)
	if errors.Is(err, sql.ErrNoRows) || denied {
		return ErrFenced
	}
	if err != nil {
		return err
	}
	var m protocol.Message
	if json.Unmarshal([]byte(raw), &m) != nil {
		return ErrFenced
	}
	switch m.Role {
	case "user":
		if p.ToolCallID != "" || index >= len(m.Images) {
			return ErrFenced
		}
		d, e := ImageDigest(m.Images[index])
		if e != nil || d != digest {
			return ErrFenced
		}
	case "tool":
		var digests []string
		if !frozen.Valid || json.Unmarshal([]byte(frozen.String), &digests) != nil || index >= len(digests) || digests[index] != digest || m.ToolCallID == "" || m.ToolCallID != p.ToolCallID {
			return ErrFenced
		}
		var complete bool
		err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins d JOIN request_envelopes r ON r.request_id=d.source_ref AND r.run_id=d.run_id AND r.session_id=d.session_id JOIN session_messages a ON a.session_id=r.session_id AND a.seq=r.answered_seq JOIN json_each(a.json,'$.tool_calls') t WHERE d.session_id=? AND d.target_ref=? AND d.kind='message' AND d.origin_class='tool_image' AND d.lineage_complete AND (?='' OR d.run_id=?) AND t.value->>'$.id'=? AND t.value->>'$.name'=? AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind='source' AND f.scope_ref='request:'||r.request_id))`, id, strconv.FormatInt(seq, 10), run, run, m.ToolCallID, m.Name).Scan(&complete)
		if err != nil {
			return err
		}
		if !complete {
			return ErrFenced
		}
	default:
		return ErrFenced
	}
	return nil
}
func checkAttachments(ctx context.Context, c *sql.Conn, a RequestAdmission) error {
	for _, p := range a.Attachments {
		if p.Caption != "" {
			if _, _, err := readCaption(ctx, c, p); err != nil {
				return err
			}
			continue
		}
		if err := checkImageSource(ctx, c, p, a.RunID); err != nil {
			return err
		}
		if a.Purpose == PurposeVision {
			var pending bool
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes r JOIN json_each(r.refs_json) f WHERE r.session_id=? AND r.purpose='vision' AND r.state<>'failed' AND f.value=?)`, a.SessionID, p.key()).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrRunAdmission
			}
		}
	}
	return nil
}

// A cache hit requires both edges, the original admitted source, a closed
// request, its hash, and the current source. Missing lineage isn't a miss.
func readCaption(ctx context.Context, q rowQuerier, p AttachmentProof) (string, string, error) {
	id, _, _, _, err := splitAttachment(p.Ref)
	if err != nil {
		return "", "", err
	}
	if err = checkImageSource(ctx, q, p, ""); err != nil {
		return "", "", err
	}
	var hash, request string
	var b []byte
	err = q.QueryRowContext(ctx, `SELECT a.hash,a.data,r.request_id FROM artifacts a JOIN derived_origins d ON d.session_id=a.session_id AND d.target_ref=a.hash AND d.kind='artifact' AND d.origin_class='vision_caption' AND d.source_kind='attachment' AND d.lineage_complete
 JOIN derived_origins o ON o.session_id=d.session_id AND o.target_ref=d.target_ref AND o.kind='artifact' AND o.source_kind='request' AND o.origin_class='vision_caption' AND o.lineage_complete
 JOIN request_envelopes r ON r.request_id=o.source_ref AND r.session_id=a.session_id AND r.state='answered' AND r.purpose='vision' AND r.lineage_complete
 JOIN json_each(r.refs_json) j ON j.value=?3
 WHERE a.session_id=?1 AND a.kind='vision_caption' AND d.source_ref=?2 AND (?4='' OR a.hash=?4)
 AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref IN ('request:'||r.request_id,'artifact:'||a.hash))`, id, p.Ref, "att:"+sha256SumHex(p.Ref), p.Caption).Scan(&hash, &b, &request)
	if errors.Is(err, sql.ErrNoRows) {
		if p.Caption != "" {
			return "", "", ErrFenced
		}
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	var v visionCaption
	if hash != "sha256:"+sha256SumHex(string(b)) || json.Unmarshal(b, &v) != nil || v.Ref != p.Ref || v.Request != request || v.Text == "" {
		return "", "", ErrFenced
	}
	return hash, v.Text, nil
}
func (s *Store) VisionCaption(ctx context.Context, p AttachmentProof) (string, string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	return readCaption(ctx, tx, p)
}
func (s *Store) SettleVisionCaption(ctx context.Context, owner RunOwner, req string, p AttachmentProof, text string, usage protocol.Usage) (string, error) {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) || len(text) > 16384 || p.Caption != "" {
		return "", ErrInvalid
	}
	b, err := json.Marshal(visionCaption{p.Ref, req, text})
	if err != nil || len(b) > 16384 {
		return "", ErrInvalid
	}
	hash := "sha256:" + sha256SumHex(string(b))
	err = s.writeTx(ctx, func(c *sql.Conn) error {
		if err := checkAnswerOwner(ctx, c, owner, req); err != nil {
			return err
		}
		id := owner.SessionID
		if err := checkDispatchOwner(ctx, c, id, &owner); err != nil {
			return err
		}
		var ok bool
		if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes r JOIN json_each(r.refs_json) j WHERE r.request_id=? AND r.session_id=? AND r.purpose='vision' AND r.state='admitted' AND r.lineage_complete AND j.value=? AND NOT EXISTS(SELECT 1 FROM source_fences f WHERE f.scope_kind='source' AND f.scope_ref='request:'||r.request_id))`, req, id, p.key()).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrInvalidTransition
		}
		if err := checkImageSource(ctx, c, p, owner.RunID); err != nil {
			return err
		}
		if err := settle(ctx, c, req, RequestAnswered, "", nil, 0); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO artifacts(session_id,hash,kind,size,created_at,data) VALUES(?,?,'vision_caption',?,?,?)`, id, hash, len(b), now(), b); err != nil {
			return err
		}
		for _, source := range [][2]string{{SourceAttachment, p.Ref}, {SourceRequest, req}} {
			if err := imageEdge(ctx, c, id, owner.RunID, "artifact", hash, source[0], source[1], "vision_caption"); err != nil {
				return err
			}
		}
		counters, _ := json.Marshal(usage)
		return updateOne(ctx, c, `UPDATE sessions SET usage_json=? WHERE id=?`, []any{string(counters), id})
	})
	if err != nil {
		return "", err
	}
	return hash, nil
}

// Recovery can read identities only. No pixels or unsupported tool history
// are reconstructed. Only successfully settled captions are selectable.
func (s *Store) VisionTools(ctx context.Context, id string, from int64) (map[int64][]AttachmentProof, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,json->>'$.tool_call_id',tool_image_digests FROM session_messages WHERE session_id=? AND seq>=? AND tool_image_digests IS NOT NULL ORDER BY seq`, id, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out map[int64][]AttachmentProof
	for rows.Next() {
		var seq int64
		var call, raw string
		if err := rows.Scan(&seq, &call, &raw); err != nil {
			return nil, err
		}
		var ds []string
		if json.Unmarshal([]byte(raw), &ds) != nil {
			return nil, ErrFenced
		}
		if out == nil {
			out = make(map[int64][]AttachmentProof)
		}
		for i, d := range ds {
			out[seq] = append(out[seq], AttachmentProof{Ref: AttachmentRef(id, seq, i, d), ToolCallID: call})
		}
	}
	return out, rows.Err()
}

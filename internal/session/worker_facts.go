package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
)

// Match the complete final sections required by the shipped review presets.
func verdictRole(text string) string {
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		k, v, ok := strings.Cut(line, "**:")
		if !ok || !strings.HasPrefix(k, "**") {
			continue
		}
		k = strings.TrimPrefix(k, "**")
		if _, seen := fields[k]; seen {
			return ""
		}
		fields[k] = strings.TrimSpace(v)
	}
	verdict := strings.Trim(fields["Verdict"], "`")
	confidence, err := strconv.ParseFloat(fields["Confidence"], 64)
	if (verdict == "correct" || verdict == "incorrect") && fields["Explanation"] != "" && err == nil && confidence >= 0 && confidence <= 1 {
		return "reviewer"
	}
	if fields["Reviewed paths"] != "" && fields["Deferred"] != "" && fields["Coverage summary"] != "" {
		return "security-reviewer"
	}
	return ""
}

const directReserve = 32

// One durable idempotency edge per fan-out, even after its undelivered
// revisions have coalesced. Neither per-recipient keys nor row counts leak.
func (s *Store) SendWorkerFact(ctx context.Context, root, sender, request, call string, to []string, kind, path, rev, body string) error {
	if request == "" || call == "" || len(to) == 0 || len(to) > 8 || !slices.Contains([]string{"fact_finding", "fact_blocker", "fact_interface_frozen"}, kind) || len(path) > 256 || !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\\r\n\x00:") || !idRE.MatchString(rev) || strings.TrimSpace(body) == "" || len(body) > 2048 || !utf8.ValidString(body) {
		return ErrInvalid
	}
	key := "fact:" + sha256SumHex(request+"\x00"+call)
	raw, _ := json.Marshal([]any{root, to, kind, path, rev, body})
	digest := sha256SumHex(string(raw))
	body = diag.MaskSecrets(body)
	return s.writeTx(ctx, func(c *sql.Conn) error {
		if err := workerMember(ctx, c, root, sender); err != nil {
			return err
		}
		blind, err := blindWorker(ctx, c, sender)
		if err != nil {
			return err
		}
		if blind {
			return ErrInvalid
		}
		var run string
		if err = c.QueryRowContext(ctx, `SELECT run_id FROM request_envelopes WHERE request_id=? AND session_id=? AND purpose='main' AND state='answered' AND run_id IS NOT NULL`, request, sender).Scan(&run); err != nil {
			return ErrRunAdmission
		}
		var prior string
		err = c.QueryRowContext(ctx, `SELECT derived_from FROM derived_origins WHERE session_id=? AND origin_class='worker_fact' AND target_ref=?`, sender, key).Scan(&prior)
		if err == nil {
			if prior != digest {
				return ErrExists
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var n int
		if err = c.QueryRowContext(ctx, `SELECT count(*) FROM derived_origins WHERE session_id=? AND run_id=? AND origin_class='worker_fact'`, sender, run).Scan(&n); err != nil {
			return err
		}
		if n >= 4 {
			return ErrInvalid
		}
		for i, id := range to {
			if id == sender || slices.Contains(to[:i], id) || workerMember(ctx, c, root, id) != nil {
				return ErrInvalid
			}
			// A sibling cannot replace a parent's visible instructions while blind.
			if _, err = c.ExecContext(ctx, `DELETE FROM worker_messages WHERE session_id=? AND recipient_id=? AND msg_kind=? AND anchor_path=? AND delivery_state='queued' AND received_at='' AND (sender_id=session_id)=?`, root, id, kind, path, sender == root); err != nil {
				return err
			}
		}
		if err = c.QueryRowContext(ctx, `SELECT count(*) FROM worker_messages WHERE session_id=?`, root).Scan(&n); err != nil {
			return err
		}
		if n+len(to) > MaxWorkerMessages-directReserve {
			return ErrInvalid
		}
		at := now()
		for _, id := range to {
			var nonce [16]byte
			if _, err = rand.Read(nonce[:]); err != nil {
				return err
			}
			if _, err = c.ExecContext(ctx, `INSERT INTO worker_messages(session_id,sender_id,recipient_id,message_id,body,created_at,msg_kind,anchor_path,anchor_rev) VALUES(?,?,?,?,?,?,?,?,?)`, root, sender, id, "factmsg_"+hex.EncodeToString(nonce[:]), body, at, kind, path, rev); err != nil {
				return err
			}
		}
		_, err = c.ExecContext(ctx, `INSERT INTO derived_origins(session_id,run_id,kind,target_ref,source_kind,source_ref,origin_class,derived_from,lineage_complete,created_at,updated_at) VALUES(?,?,'message',?,'request',?,'worker_fact',?,1,?,?)`, sender, run, key, request, digest, at, at)
		return err
	})
}

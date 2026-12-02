// Package evindex is the evidence lane's index as derived tables in a SQLite database (design
// 05 §7, EXP-006): unit locators, unit lengths and 64-bit hashes of tokens, never text. Its BM25
// ranking is sessionlog.Index's, term for term, so the two agree up to hash collisions. Research
// code: nothing here is on a run path, and it never opens a workspace database.
package evindex

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	_ "github.com/mattn/go-sqlite3"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// Schema is every table and index the store creates. It holds no transcript text: a unit is a
// locator (session id, message seq, ordinal of the unit among that message's units), a kind code
// and a token count; a posting is a term hash, a unit and a term frequency.
const Schema = `
CREATE TABLE IF NOT EXISTS ev_units (
	unit    INTEGER PRIMARY KEY,
	session TEXT    NOT NULL,
	seq     INTEGER NOT NULL,
	ord     INTEGER NOT NULL,
	kind    INTEGER NOT NULL,
	len     INTEGER NOT NULL,
	UNIQUE (session, seq, ord)
) STRICT;
CREATE TABLE IF NOT EXISTS ev_postings (
	term INTEGER NOT NULL,
	unit INTEGER NOT NULL,
	tf   INTEGER NOT NULL,
	PRIMARY KEY (term, unit)
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS ev_stats (
	id    INTEGER PRIMARY KEY CHECK (id = 1),
	units INTEGER NOT NULL,
	total INTEGER NOT NULL,
	next  INTEGER NOT NULL
) STRICT;
INSERT OR IGNORE INTO ev_stats VALUES (1, 0, 0, 1);
`

// PurgeIndex lets Purge find a unit's postings without scanning the table. A bulk build creates it
// after loading (EnsurePurgeIndex), so the load does not maintain it row by row.
const PurgeIndex = `CREATE INDEX IF NOT EXISTS ev_postings_unit ON ev_postings(unit)`

// Hash is the stored form of a token: FNV-1a 64 of its bytes, as a signed integer.
func Hash(token string) int64 {
	h := fnv.New64a()
	h.Write([]byte(token))
	return int64(h.Sum64())
}

var kinds = []sessionlog.Kind{"", sessionlog.KindUser, sessionlog.KindAssistant, sessionlog.KindCall,
	sessionlog.KindResult, sessionlog.KindAction, sessionlog.KindSession}

func kindCode(k sessionlog.Kind) int {
	if i := slices.Index(kinds, k); i > 0 {
		return i
	}
	return 0
}

// Store is one index database. It holds a single connection, as Core's store does.
type Store struct {
	db     *sql.DB
	tok    sessionlog.Tokenizer
	params sessionlog.BM25
}

// Open opens or creates the index at path with Core's connection settings (one connection,
// synchronous=NORMAL, WAL, busy timeout) and creates the tables.
func Open(ctx context.Context, path string, t sessionlog.Tokenizer, p sessionlog.BM25) (*Store, error) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?_busy_timeout=5000&_synchronous=NORMAL&_journal_mode=WAL", filepath.ToSlash(path)))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.ExecContext(ctx, Schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, tok: t, params: p}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB is the underlying handle, for measurements (page counts, checkpoints, residue queries).
func (s *Store) DB() *sql.DB { return s.db }

// EnsurePurgeIndex creates PurgeIndex.
func (s *Store) EnsurePurgeIndex(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, PurgeIndex)
	return err
}

type posting struct {
	term int64
	unit int64
	tf   int64
}

// postingBatch is how many postings one INSERT statement carries (3 parameters each, far below
// SQLite's parameter limit).
const postingBatch = 256

// Add indexes units in one transaction: their locators, their postings and the corpus totals. The
// units of one message must be added in one call, in message order: a unit's ordinal is its position
// among the units of its (session, seq) in the call, and a repeated locator fails the transaction.
func (s *Store) Add(ctx context.Context, units []sessionlog.Unit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n, total, next int64
	if err := tx.QueryRowContext(ctx, `SELECT units, total, next FROM ev_stats WHERE id = 1`).Scan(&n, &total, &next); err != nil {
		return err
	}
	insUnit, err := tx.PrepareContext(ctx, `INSERT INTO ev_units(unit, session, seq, ord, kind, len) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insUnit.Close()
	type loc struct {
		session string
		seq     int64
	}
	ords := map[loc]int{}
	var ps []posting
	tf := map[int64]int64{}
	for _, u := range units {
		clear(tf)
		length := int64(0)
		sessionlog.Stream(u.Text, s.tok, func(tok string) {
			tf[Hash(tok)]++
			length++
		})
		l := loc{u.SessionID, u.FirstSeq}
		if _, err := insUnit.ExecContext(ctx, next, u.SessionID, u.FirstSeq, ords[l], kindCode(u.Kind), length); err != nil {
			return fmt.Errorf("unit %s#%d: %w", u.SessionID, u.FirstSeq, err)
		}
		ords[l]++
		for term, c := range tf {
			ps = append(ps, posting{term, next, c})
		}
		n++
		total += length
		next++
	}
	// Inserting in key order keeps the load sequential in the postings B-tree.
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].term != ps[j].term {
			return ps[i].term < ps[j].term
		}
		return ps[i].unit < ps[j].unit
	})
	if err := insertPostings(ctx, tx, ps); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ev_stats SET units = ?, total = ?, next = ? WHERE id = 1`, n, total, next); err != nil {
		return err
	}
	return tx.Commit()
}

func insertPostings(ctx context.Context, tx *sql.Tx, ps []posting) error {
	stmt := func(rows int) string {
		return "INSERT INTO ev_postings(term, unit, tf) VALUES " + strings.TrimSuffix(strings.Repeat("(?, ?, ?), ", rows), ", ")
	}
	full, err := tx.PrepareContext(ctx, stmt(postingBatch))
	if err != nil {
		return err
	}
	defer full.Close()
	args := make([]any, 0, 3*postingBatch)
	for len(ps) > 0 {
		chunk := ps[:min(postingBatch, len(ps))]
		ps = ps[len(chunk):]
		args = args[:0]
		for _, p := range chunk {
			args = append(args, p.term, p.unit, p.tf)
		}
		if len(chunk) == postingBatch {
			_, err = full.ExecContext(ctx, args...)
		} else {
			_, err = tx.ExecContext(ctx, stmt(len(chunk)), args...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Purge removes every unit of session and its postings in one transaction and returns how many
// units it removed.
func (s *Store) Purge(ctx context.Context, session string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT unit, len FROM ev_units WHERE session = ?`, session)
	if err != nil {
		return 0, err
	}
	var ids []int64
	var length int64
	for rows.Next() {
		var id, l int64
		if err := rows.Scan(&id, &l); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		length += l
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ev_postings WHERE unit = ?`, id); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ev_units WHERE session = ?`, session); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ev_stats SET units = units - ?, total = total - ? WHERE id = 1`, len(ids), length); err != nil {
		return 0, err
	}
	return len(ids), tx.Commit()
}

// Hit is one ranked unit: its locator, BM25 score and coverage (sessionlog.UnitHit.Coverage: the
// idf share of the query's indexed terms the unit holds).
type Hit struct {
	Unit     int64
	Session  string
	Seq      int64
	Ord      int
	Score    float64
	Coverage float64
}

// Search ranks units by BM25 against query and returns the best k (all when k <= 0). Scores are
// computed in Go by sessionlog.Index's formula, in the same term order, so equal postings give equal
// scores bit for bit; ties break by unit id, which follows insertion order as sessionlog's unit index
// does.
func (s *Store) Search(ctx context.Context, query string, k int) ([]Hit, error) {
	var terms []int64
	for _, t := range sessionlog.Distinct(query, s.tok) {
		if h := Hash(t); !slices.Contains(terms, h) {
			terms = append(terms, h)
		}
	}
	var n, total int64
	if err := s.db.QueryRowContext(ctx, `SELECT units, total FROM ev_stats WHERE id = 1`).Scan(&n, &total); err != nil {
		return nil, err
	}
	if len(terms) == 0 || n == 0 {
		return nil, nil
	}
	avgLen := float64(total) / float64(n)
	k1, b := s.params.K1, s.params.B
	scores := map[int64]float64{}
	weight := map[int64]float64{} // unit -> idf of the terms it holds
	lens := map[int64]int64{}
	totalIDF := 0.0
	for _, term := range terms {
		rows, err := s.db.QueryContext(ctx, `SELECT p.unit, p.tf, u.len FROM ev_postings p JOIN ev_units u ON u.unit = p.unit WHERE p.term = ?`, term)
		if err != nil {
			return nil, err
		}
		var ps []posting
		for rows.Next() {
			var p posting
			var l int64
			if err := rows.Scan(&p.unit, &p.tf, &l); err != nil {
				rows.Close()
				return nil, err
			}
			lens[p.unit] = l
			ps = append(ps, p)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if len(ps) == 0 {
			continue
		}
		df := float64(len(ps))
		idf := math.Log(1 + (float64(n)-df+0.5)/(df+0.5))
		totalIDF += idf
		for _, p := range ps {
			tf := float64(p.tf)
			norm := 1 - b + b*float64(lens[p.unit])/avgLen
			scores[p.unit] += idf * tf * (k1 + 1) / (tf + k1*norm)
			weight[p.unit] += idf
		}
	}
	hits := make([]Hit, 0, len(scores))
	for u, sc := range scores {
		cov := weight[u]
		if totalIDF > 0 {
			cov /= totalIDF
		}
		hits = append(hits, Hit{Unit: u, Score: sc, Coverage: cov})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Unit < hits[j].Unit
	})
	if k > 0 && len(hits) > k {
		hits = hits[:k]
	}
	for i := range hits {
		if err := s.db.QueryRowContext(ctx, `SELECT session, seq, ord FROM ev_units WHERE unit = ?`, hits[i].Unit).
			Scan(&hits[i].Session, &hits[i].Seq, &hits[i].Ord); err != nil {
			return nil, err
		}
	}
	return hits, nil
}

// Stats are the corpus totals the scores use.
func (s *Store) Stats(ctx context.Context) (units, total int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT units, total FROM ev_stats WHERE id = 1`).Scan(&units, &total)
	return units, total, err
}

// Digest is a SHA-256 over the index content with unit ids replaced by locators: two stores with the
// same units and postings have the same digest whatever ids they assigned (a purged store and a
// rebuild without the purged sessions, EXP-006 H-ST-3).
func (s *Store) Digest(ctx context.Context) (string, error) {
	units, total, err := s.Stats(ctx)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d %d\n", units, total)
	rows, err := s.db.QueryContext(ctx, `SELECT u.session, u.seq, u.ord, u.kind, u.len, COALESCE(p.term, 0), COALESCE(p.tf, 0)
		FROM ev_units u LEFT JOIN ev_postings p ON p.unit = u.unit ORDER BY u.session, u.seq, u.ord, p.term`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var buf [8]byte
	for rows.Next() {
		var session string
		var seq, ord, kind, length, term, tf int64
		if err := rows.Scan(&session, &seq, &ord, &kind, &length, &term, &tf); err != nil {
			return "", err
		}
		h.Write([]byte(session))
		h.Write([]byte{0})
		for _, v := range []int64{seq, ord, kind, length, term, tf} {
			binary.LittleEndian.PutUint64(buf[:], uint64(v))
			h.Write(buf[:])
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

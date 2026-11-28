//go:build unix

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// relearnSchema keeps the naturalist's decisions about banks that seem to have
// changed how they write.
const relearnSchema = `
CREATE TABLE IF NOT EXISTS relearns (
  id INTEGER PRIMARY KEY, bank TEXT NOT NULL, decision TEXT NOT NULL, reason TEXT NOT NULL,
  alerts TEXT NOT NULL DEFAULT '[]', draft INTEGER NOT NULL DEFAULT 0,
  in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS relearns_bank ON relearns(bank, created);`

// Relearn is one decision: relearn, wait or ignore.
type Relearn struct {
	ID       int64   `json:"id"`
	Bank     string  `json:"bank"`
	Decision string  `json:"decision"`
	Reason   string  `json:"reason"`
	Alerts   []int64 `json:"alerts"`
	Draft    int64   `json:"draft,omitempty"`
	Created  int64   `json:"created"`
	In, Out  int     `json:"-"`
}

func (s *Store) AddRelearn(r *Relearn) error {
	ids, err := json.Marshal(r.Alerts)
	if err != nil {
		return err
	}
	return s.tx(func(tx *sql.Tx) error {
		r.Created = now()
		res, err := tx.Exec(`INSERT INTO relearns(bank,decision,reason,alerts,draft,in_tokens,out_tokens,created) VALUES(?,?,?,?,?,?,?,?)`,
			r.Bank, r.Decision, r.Reason, string(ids), r.Draft, r.In, r.Out, r.Created)
		if err != nil {
			return err
		}
		if r.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return event(tx, 0, "relearn", map[string]any{"bank": r.Bank, "decision": r.Decision})
	})
}

// SetRelearnDraft links a decision to the answers drafted for it.
func (s *Store) SetRelearnDraft(id, draft int64) error {
	_, err := s.db.Exec(`UPDATE relearns SET draft=? WHERE id=?`, draft, id)
	return err
}

// LastRelearn returns the bank's newest decision since a time, or nil.
func (s *Store) LastRelearn(bank string, since time.Time) (*Relearn, error) {
	var r Relearn
	var ids string
	err := s.db.QueryRow(`SELECT id,bank,decision,reason,alerts,draft,created FROM relearns WHERE bank=? AND created>=? ORDER BY id DESC LIMIT 1`,
		bank, since.UnixMilli()).Scan(&r.ID, &r.Bank, &r.Decision, &r.Reason, &ids, &r.Draft, &r.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, json.Unmarshal([]byte(ids), &r.Alerts)
}

// Scores returns the practice and hidden scores of a bank's parser in use.
func (s *Store) Scores(bank string) (train, holdout float64, ok bool, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(c.train,0),COALESCE(c.holdout,0) FROM runs r JOIN creatures c ON c.id=r.best
		WHERE r.bank=? AND r.status='done' AND r.reason='target' ORDER BY r.id DESC LIMIT 1`, bank).Scan(&train, &holdout)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	return train, holdout, err == nil, err
}

func relearnTokensSince(db *sql.DB, t time.Time) (n int, err error) {
	err = db.QueryRow(`SELECT COALESCE(SUM(in_tokens+out_tokens),0) FROM relearns WHERE created>=?`, t.UnixMilli()).Scan(&n)
	return
}

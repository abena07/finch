//go:build unix

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const draftSchema = `
CREATE TABLE IF NOT EXISTS drafts (
  id INTEGER PRIMARY KEY, bank TEXT NOT NULL, status TEXT NOT NULL, samples TEXT NOT NULL DEFAULT '[]',
  model TEXT NOT NULL DEFAULT '', in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL);`

// Draft is a set of suggested answers waiting for the owner to check.
type Draft struct {
	ID      int64           `json:"id"`
	Bank    string          `json:"bank"`
	Status  string          `json:"status"` // ready or approved
	Samples json.RawMessage `json:"samples"`
	Model   string          `json:"model"`
	In      int             `json:"in_tokens"`
	Out     int             `json:"out_tokens"`
}

func (s *Store) AddDraft(d *Draft) error {
	res, err := s.db.Exec(`INSERT INTO drafts(bank,status,samples,model,in_tokens,out_tokens,created) VALUES(?,'ready',?,?,?,?,?)`,
		d.Bank, string(d.Samples), d.Model, d.In, d.Out, now())
	if err != nil {
		return err
	}
	d.Status = "ready"
	d.ID, err = res.LastInsertId()
	return err
}

func scanDraft(scan func(...any) error) (*Draft, error) {
	var d Draft
	var samples string
	err := scan(&d.ID, &d.Bank, &d.Status, &samples, &d.Model, &d.In, &d.Out)
	d.Samples = json.RawMessage(samples)
	return &d, err
}

const draftCols = `id,bank,status,samples,model,in_tokens,out_tokens`

// Draft returns one draft, or nil.
func (s *Store) Draft(id int64) (*Draft, error) {
	d, err := scanDraft(s.db.QueryRow(`SELECT `+draftCols+` FROM drafts WHERE id=?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// ReadyDrafts returns the drafts that still need checking.
func (s *Store) ReadyDrafts() ([]*Draft, error) {
	rows, err := s.db.Query(`SELECT ` + draftCols + ` FROM drafts WHERE status='ready' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Draft{}
	for rows.Next() {
		d, err := scanDraft(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CloseDraft marks a draft approved or discarded and drops its texts.
func (s *Store) CloseDraft(id int64, status string) error {
	_, err := s.db.Exec(`UPDATE drafts SET status=?,samples='[]' WHERE id=?`, status, id)
	return err
}

// TokensSince counts the tokens used for claude since a time: evolution calls
// (reserved ones count until they finish), drafted labels and report notes.
func (s *Store) TokensSince(t time.Time) (int, error) {
	var calls, drafts int
	ms := t.UnixMilli()
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(COALESCE(in_tokens+out_tokens,reserved)),0) FROM llm_calls WHERE started>=?`, ms).Scan(&calls); err != nil {
		return 0, err
	}
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(in_tokens+out_tokens),0) FROM drafts WHERE created>=?`, ms).Scan(&drafts); err != nil {
		return 0, err
	}
	notes, err := notesTokensSince(s.db, t)
	if err != nil {
		return 0, err
	}
	links, err := linksTokensSince(s.db, t)
	if err != nil {
		return 0, err
	}
	relearns, err := relearnTokensSince(s.db, t)
	if err != nil {
		return 0, err
	}
	notified, err := notifyTokensSince(s.db, t)
	return calls + drafts + notes + links + relearns + notified, err
}

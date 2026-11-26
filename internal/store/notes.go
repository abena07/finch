//go:build unix

package store

import (
	"database/sql"
	"errors"
	"time"
)

// noteSchema keeps the naturalist's note for each month's report, so asking
// twice costs nothing.
const noteSchema = `
CREATE TABLE IF NOT EXISTS report_notes (
  month TEXT NOT NULL, currency TEXT NOT NULL, note TEXT NOT NULL, model TEXT NOT NULL DEFAULT '',
  in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL,
  PRIMARY KEY (month, currency));`

// Note is the naturalist's note for one month and currency.
type Note struct {
	Month    string `json:"month"`
	Currency string `json:"currency"`
	Note     string `json:"note"`
	Model    string `json:"model"`
	In       int    `json:"-"`
	Out      int    `json:"-"`
}

// Note returns the saved note, or nil if there is none.
func (s *Store) Note(month, currency string) (*Note, error) {
	n := Note{Month: month, Currency: currency}
	err := s.db.QueryRow(`SELECT note,model FROM report_notes WHERE month=? AND currency=?`, month, currency).Scan(&n.Note, &n.Model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &n, err
}

// SaveNote keeps a note. The first one for a month and currency wins.
func (s *Store) SaveNote(n *Note) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO report_notes(month,currency,note,model,in_tokens,out_tokens,created) VALUES(?,?,?,?,?,?,?)`,
		n.Month, n.Currency, n.Note, n.Model, n.In, n.Out, now())
	return err
}

func notesTokensSince(db *sql.DB, t time.Time) (n int, err error) {
	err = db.QueryRow(`SELECT COALESCE(SUM(in_tokens+out_tokens),0) FROM report_notes WHERE created>=?`, t.UnixMilli()).Scan(&n)
	return
}

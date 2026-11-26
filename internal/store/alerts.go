//go:build unix

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const alertSchema = `
CREATE TABLE IF NOT EXISTS senders (sender TEXT PRIMARY KEY, bank TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS alerts (
  id INTEGER PRIMARY KEY, received INTEGER NOT NULL, sender TEXT NOT NULL, text TEXT NOT NULL,
  bank TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, creature INTEGER, parsed TEXT,
  assumed_date INTEGER NOT NULL DEFAULT 0, repeat_of INTEGER, tries INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS alerts_status ON alerts(status);`

// Alert statuses.
const (
	Pending        = "pending"         // waiting to be read
	Parsed         = "parsed"          // a transaction
	NotTransaction = "not_transaction" // a code, promo or failed payment
	Unknown        = "unknown"         // no parser for this sender yet
	Unread         = "unread"          // the parser failed or did not recognise it
)

type Alert struct {
	ID          int64           `json:"id"`
	Received    int64           `json:"received"`
	Sender      string          `json:"sender"`
	Text        string          `json:"text"`
	Bank        string          `json:"bank"`
	Status      string          `json:"status"`
	Creature    int64           `json:"creature,omitempty"`
	Parsed      json.RawMessage `json:"parsed,omitempty"`
	AssumedDate bool            `json:"assumed_date"`
	RepeatOf    int64           `json:"possible_repeat_of,omitempty"`
	Chosen      string          `json:"-"` // a bank the owner picked for this alert
	Tries       int             `json:"-"`
}

// repeatWindow is how soon an identical text counts as the same delivery. Later
// ones are kept and flagged, since two real payments can read the same.
const repeatWindow = 10 * time.Minute

// AddAlert stores a new alert before anything else happens to it. If the same
// text just arrived, it returns that alert and true.
func (s *Store) AddAlert(sender, text string, at time.Time) (a *Alert, duplicate bool, err error) {
	var id int64
	err = s.tx(func(tx *sql.Tx) error {
		var prev, when int64
		err := tx.QueryRow(`SELECT id,received FROM alerts WHERE sender=? AND text=? ORDER BY id DESC LIMIT 1`, sender, text).Scan(&prev, &when)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prev != 0 && at.UnixMilli()-when < repeatWindow.Milliseconds() {
			id, duplicate = prev, true
			return nil
		}
		var repeat any
		if prev != 0 {
			repeat = prev
		}
		res, err := tx.Exec(`INSERT INTO alerts(received,sender,text,status,repeat_of) VALUES(?,?,?,?,?)`, at.UnixMilli(), sender, text, Pending, repeat)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, false, err
	}
	a, err = s.Alert(id)
	return a, duplicate, err
}

const alertCols = `id,received,sender,text,bank,status,COALESCE(creature,0),COALESCE(parsed,''),assumed_date,COALESCE(repeat_of,0),tries,chosen`

func scanAlert(scan func(...any) error) (*Alert, error) {
	var a Alert
	var parsed string
	if err := scan(&a.ID, &a.Received, &a.Sender, &a.Text, &a.Bank, &a.Status, &a.Creature, &parsed, &a.AssumedDate, &a.RepeatOf, &a.Tries, &a.Chosen); err != nil {
		return nil, err
	}
	if parsed != "" {
		a.Parsed = json.RawMessage(parsed)
	}
	return &a, nil
}

// Alert returns one alert, or nil.
func (s *Store) Alert(id int64) (*Alert, error) {
	a, err := scanAlert(s.db.QueryRow(`SELECT `+alertCols+` FROM alerts WHERE id=?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

// Alerts returns alerts with a status (or all, if empty), oldest first.
func (s *Store) Alerts(status string, limit int) ([]*Alert, error) {
	rows, err := s.db.Query(`SELECT `+alertCols+` FROM alerts WHERE ?1='' OR status=?1 ORDER BY id LIMIT ?2`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Alert{}
	for rows.Next() {
		a, err := scanAlert(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountTry records an attempt to read an alert and returns the total.
func (s *Store) CountTry(id int64) (n int, err error) {
	err = s.db.QueryRow(`UPDATE alerts SET tries=tries+1 WHERE id=? RETURNING tries`, id).Scan(&n)
	return
}

// FinishAlert saves the outcome of a pending alert, once. The public event says
// only which bank and what happened.
func (s *Store) FinishAlert(a *Alert) error {
	return s.tx(func(tx *sql.Tx) error {
		var parsed, creature any
		if a.Parsed != nil {
			parsed = string(a.Parsed)
		}
		if a.Creature != 0 {
			creature = a.Creature
		}
		res, err := tx.Exec(`UPDATE alerts SET bank=?,status=?,creature=?,parsed=?,assumed_date=? WHERE id=? AND status=? AND chosen=?`,
			a.Bank, a.Status, creature, parsed, a.AssumedDate, a.ID, Pending, a.Chosen)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return event(tx, 0, "alert", map[string]any{"bank": a.Bank, "status": a.Status})
	})
}

// SetAlertBank moves one alert to another bank and reads it again. It reports
// whether there was an alert with text left to read.
func (s *Store) SetAlertBank(id int64, bank string) (bool, error) {
	res, err := s.db.Exec(`UPDATE alerts SET chosen=?,bank='',status=?,tries=0,parsed=NULL,creature=NULL,assumed_date=0 WHERE id=? AND text<>''`, bank, Pending, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteAlert removes one alert for good and reports whether it existed.
func (s *Store) DeleteAlert(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM alerts WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetSender links a sender to a bank and puts its waiting alerts back in line.
func (s *Store) SetSender(sender, bank string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO senders(sender,bank) VALUES(?,?) ON CONFLICT(sender) DO UPDATE SET bank=excluded.bank`, sender, bank); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE alerts SET status=?,tries=0 WHERE sender=? AND status IN (?,?) AND text<>'' AND chosen=''`, Pending, sender, Unknown, Unread)
		return err
	})
}

// Requeue puts a bank's unread alerts back in line, after it gets a new parser.
func (s *Store) Requeue(bank string) error {
	_, err := s.db.Exec(`UPDATE alerts SET status=?1,tries=0 WHERE text<>'' AND status IN (?2,?3) AND (chosen=?4 OR chosen='' AND sender IN (SELECT sender FROM senders WHERE bank=?4))`, Pending, Unknown, Unread, bank)
	return err
}

// SenderBank returns the bank for a sender, or "".
func (s *Store) SenderBank(sender string) (bank string, err error) {
	err = s.db.QueryRow(`SELECT bank FROM senders WHERE sender=?`, sender).Scan(&bank)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// Parser returns the bank's newest parser that reached its target, or nil.
func (s *Store) Parser(bank string) (*Creature, error) {
	var c Creature
	err := s.db.QueryRow(`SELECT c.id,c.run,c.code FROM runs r JOIN creatures c ON c.id=r.best
		WHERE r.bank=? AND r.status='done' AND r.reason='target' ORDER BY r.id DESC LIMIT 1`, bank).Scan(&c.ID, &c.Run, &c.Code)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}

// ForgetTexts deletes the original text of alerts received before a time. What
// was read from them is kept.
func (s *Store) ForgetTexts(before time.Time) error {
	_, err := s.db.Exec(`UPDATE alerts SET text='',status=CASE status WHEN ? THEN ? ELSE status END WHERE received<? AND text<>''`, Pending, Unread, before.UnixMilli())
	return err
}

// AlertCounts returns the number of alerts per bank, for the public page.
func (s *Store) AlertCounts() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT bank,COUNT(*) FROM alerts WHERE status<>? GROUP BY bank`, Pending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var b string
		var n int
		if err := rows.Scan(&b, &n); err != nil {
			return nil, err
		}
		out[b] = n
	}
	return out, rows.Err()
}

const subSchema = `CREATE TABLE IF NOT EXISTS cancelled (key TEXT PRIMARY KEY, at INTEGER NOT NULL);`

// Cancelled returns the subscriptions marked cancelled, with when.
func (s *Store) Cancelled() (map[string]time.Time, error) {
	rows, err := s.db.Query(`SELECT key,at FROM cancelled`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var k string
		var at int64
		if err := rows.Scan(&k, &at); err != nil {
			return nil, err
		}
		out[k] = time.UnixMilli(at)
	}
	return out, rows.Err()
}

// SetCancelled marks a subscription cancelled at a time, or not cancelled.
func (s *Store) SetCancelled(key string, at time.Time, cancelled bool) error {
	if !cancelled {
		_, err := s.db.Exec(`DELETE FROM cancelled WHERE key=?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO cancelled(key,at) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET at=excluded.at`, key, at.UnixMilli())
	return err
}

//go:build unix

package store

import (
	"database/sql"
	"time"
)

// notifySchema records each phone notification, so one change is told once.
const notifySchema = `
CREATE TABLE IF NOT EXISTS notifications (
  id INTEGER PRIMARY KEY, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL, body TEXT NOT NULL,
  sent INTEGER NOT NULL, error TEXT NOT NULL DEFAULT '',
  in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS notification_answers (
  notification INTEGER PRIMARY KEY, action TEXT NOT NULL, done INTEGER NOT NULL);`

// Notification is one message for the owner's phone.
type Notification struct {
	ID      int64  `json:"id"`
	Key     string `json:"-"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Sent    bool   `json:"sent"`
	Error   string `json:"error,omitempty"`
	Created int64  `json:"created"`
	Answer  string `json:"answer,omitempty"` // a button pressed on it, such as fine or cancel
	In, Out int    `json:"-"`
}

func (s *Store) Notified(key string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE key=?`, key).Scan(&n)
	return n > 0, err
}

// AddNotification records a notification before it is sent, and sets its ID.
// It reports false if one with the same key exists, so each change is told once.
func (s *Store) AddNotification(n *Notification) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO notifications(key,title,body,sent,error,in_tokens,out_tokens,created) VALUES(?,?,?,?,?,?,?,?)`,
		n.Key, n.Title, n.Body, n.Sent, n.Error, n.In, n.Out, now())
	if err != nil {
		return false, err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return false, nil
	}
	n.ID, err = res.LastInsertId()
	return true, err
}

// MarkSent records whether a notification reached the phone.
func (s *Store) MarkSent(id int64, sent bool, errText string) error {
	_, err := s.db.Exec(`UPDATE notifications SET sent=?,error=? WHERE id=?`, sent, errText, id)
	return err
}

// Answer records the first button pressed on a notification. It reports false
// if one was pressed already.
func (s *Store) Answer(id int64, action string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO notification_answers(notification,action,done) SELECT id,?,? FROM notifications WHERE id=?`, action, now(), id)
	if err != nil {
		return false, err
	}
	c, err := res.RowsAffected()
	return c > 0, err
}

// Notifications lists the newest first.
func (s *Store) Notifications(limit int) ([]*Notification, error) {
	rows, err := s.db.Query(`SELECT n.id,n.title,n.body,n.sent,n.error,n.created,COALESCE(a.action,'') FROM notifications n
		LEFT JOIN notification_answers a ON a.notification=n.id ORDER BY n.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.Sent, &n.Error, &n.Created, &n.Answer); err != nil {
			return nil, err
		}
		out = append(out, &n)
	}
	return out, rows.Err()
}

func notifyTokensSince(db *sql.DB, t time.Time) (n int, err error) {
	err = db.QueryRow(`SELECT COALESCE(SUM(in_tokens+out_tokens),0) FROM notifications WHERE created>=?`, t.UnixMilli()).Scan(&n)
	return
}

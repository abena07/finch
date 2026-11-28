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
  in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0, created INTEGER NOT NULL);`

// Notification is one message for the owner's phone.
type Notification struct {
	ID      int64  `json:"id"`
	Key     string `json:"-"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Sent    bool   `json:"sent"`
	Error   string `json:"error,omitempty"`
	Created int64  `json:"created"`
	In, Out int    `json:"-"`
}

func (s *Store) Notified(key string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE key=?`, key).Scan(&n)
	return n > 0, err
}

// AddNotification records a notification. A second one with the same key is ignored.
func (s *Store) AddNotification(n *Notification) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO notifications(key,title,body,sent,error,in_tokens,out_tokens,created) VALUES(?,?,?,?,?,?,?,?)`,
		n.Key, n.Title, n.Body, n.Sent, n.Error, n.In, n.Out, now())
	return err
}

// Notifications lists the newest first.
func (s *Store) Notifications(limit int) ([]*Notification, error) {
	rows, err := s.db.Query(`SELECT id,title,body,sent,error,created FROM notifications ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.Sent, &n.Error, &n.Created); err != nil {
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

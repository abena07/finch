//go:build unix

package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// linkSchema keeps each link found in a text and what the scout saw there.
const linkSchema = `
CREATE TABLE IF NOT EXISTS links (
  id INTEGER PRIMARY KEY, alert INTEGER NOT NULL, url TEXT NOT NULL, status TEXT NOT NULL,
  verdict TEXT NOT NULL DEFAULT '', reasons TEXT NOT NULL DEFAULT '[]', final_url TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', screenshot BLOB,
  in_tokens INTEGER NOT NULL DEFAULT 0, out_tokens INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL, done INTEGER);
CREATE INDEX IF NOT EXISTS links_status ON links(status);`

const (
	LinkPending = "pending"
	LinkDone    = "done"
	LinkFailed  = "failed"
)

// Link is one link from one text, and the scout's findings.
type Link struct {
	ID       int64    `json:"id"`
	Alert    int64    `json:"alert"`
	URL      string   `json:"url"`
	Status   string   `json:"status"`
	Verdict  string   `json:"verdict"`
	Reasons  []string `json:"reasons"`
	FinalURL string   `json:"final_url"`
	Title    string   `json:"title"`
	Note     string   `json:"note"`
	Shot     bool     `json:"screenshot"`
	Created  int64    `json:"created"`
	// set when finishing
	In, Out    int    `json:"-"`
	Screenshot []byte `json:"-"`
}

func (s *Store) AddLink(alert int64, url string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO links(alert,url,status,created) VALUES(?,?,?,?)`, alert, url, LinkPending, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Recent finds a finished check of the same link since a time, so a link
// pasted again is not opened again.
func (s *Store) RecentLink(url string, since time.Time) (*Link, error) {
	list, err := s.queryLinks(`WHERE url=? AND status=? AND done>=? ORDER BY id DESC LIMIT 1`, url, LinkDone, since.UnixMilli())
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (s *Store) PendingLinks() ([]*Link, error) {
	return s.queryLinks(`WHERE status=? ORDER BY id`, LinkPending)
}

// Links lists the newest checks first.
func (s *Store) Links(limit int) ([]*Link, error) {
	return s.queryLinks(`ORDER BY id DESC LIMIT ?`, limit)
}

func (s *Store) queryLinks(where string, args ...any) ([]*Link, error) {
	rows, err := s.db.Query(`SELECT id,alert,url,status,verdict,reasons,final_url,title,note,screenshot IS NOT NULL,created FROM links `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Link{}
	for rows.Next() {
		var l Link
		var reasons string
		if err := rows.Scan(&l.ID, &l.Alert, &l.URL, &l.Status, &l.Verdict, &reasons, &l.FinalURL, &l.Title, &l.Note, &l.Shot, &l.Created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(reasons), &l.Reasons); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// FinishLink records the outcome. A screenshot is given as base64.
func (s *Store) FinishLink(l *Link, screenshot64 string) error {
	reasons, err := json.Marshal(l.Reasons)
	if err != nil {
		return err
	}
	var shot any
	if screenshot64 != "" {
		b, err := base64.StdEncoding.DecodeString(screenshot64)
		if err == nil {
			shot = b
		}
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE links SET status=?,verdict=?,reasons=?,final_url=?,title=?,note=?,screenshot=?,in_tokens=?,out_tokens=?,done=? WHERE id=?`,
			l.Status, l.Verdict, string(reasons), l.FinalURL, l.Title, l.Note, shot, l.In, l.Out, now(), l.ID); err != nil {
			return err
		}
		return event(tx, 0, "link", map[string]any{"id": l.ID, "verdict": l.Verdict})
	})
}

// LinkShot returns a link's screenshot, or nil.
func (s *Store) LinkShot(id int64) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(`SELECT screenshot FROM links WHERE id=?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func linksTokensSince(db *sql.DB, t time.Time) (n int, err error) {
	err = db.QueryRow(`SELECT COALESCE(SUM(in_tokens+out_tokens),0) FROM links WHERE created>=?`, t.UnixMilli()).Scan(&n)
	return
}

// SetLinkShot copies a screenshot from an earlier check of the same link.
func (s *Store) SetLinkShot(id int64, shot []byte) error {
	_, err := s.db.Exec(`UPDATE links SET screenshot=? WHERE id=?`, shot, id)
	return err
}

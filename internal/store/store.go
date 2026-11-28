//go:build unix

// Package store keeps all evolution state in SQLite. Every step is one
// transaction, so a crash leaves a state the engine can resume from.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS runs (
  id INTEGER PRIMARY KEY, bank TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'running',
  reason TEXT NOT NULL DEFAULT '', config TEXT NOT NULL, samples TEXT NOT NULL,
  best INTEGER, started INTEGER NOT NULL, finished INTEGER);
CREATE UNIQUE INDEX IF NOT EXISTS one_running ON runs(bank) WHERE status = 'running';
CREATE TABLE IF NOT EXISTS generations (
  run INTEGER NOT NULL REFERENCES runs(id), gen INTEGER NOT NULL,
  started INTEGER NOT NULL, finished INTEGER, journal TEXT, decision TEXT, PRIMARY KEY (run, gen));
CREATE TABLE IF NOT EXISTS creatures (
  id INTEGER PRIMARY KEY, run INTEGER NOT NULL REFERENCES runs(id), gen INTEGER NOT NULL,
  slot INTEGER NOT NULL, parent INTEGER REFERENCES creatures(id), code TEXT NOT NULL,
  status TEXT NOT NULL, alive INTEGER NOT NULL, train REAL NOT NULL DEFAULT 0,
  holdout REAL NOT NULL DEFAULT 0, mistakes TEXT NOT NULL DEFAULT '[]',
  failures TEXT NOT NULL DEFAULT '{}', UNIQUE (run, gen, slot));
CREATE TABLE IF NOT EXISTS llm_calls (
  id INTEGER PRIMARY KEY, run INTEGER NOT NULL REFERENCES runs(id), gen INTEGER NOT NULL,
  slot INTEGER NOT NULL, kind TEXT NOT NULL, reserved INTEGER NOT NULL, model TEXT NOT NULL DEFAULT '',
  in_tokens INTEGER, out_tokens INTEGER, error TEXT NOT NULL DEFAULT '', started INTEGER NOT NULL, ms INTEGER);
CREATE TABLE IF NOT EXISTS events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, run INTEGER NOT NULL, type TEXT NOT NULL,
  data TEXT NOT NULL, at INTEGER NOT NULL);`

// ErrBudget means a call could push the run over its token budget.
var ErrBudget = errors.New("token budget reached")

type Store struct {
	db   *sql.DB
	lock *os.File
}

// Open locks the database, so two processes can never evolve the same run.
func Open(path string) (*Store, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%s is in use by another finch: %w", path, err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err == nil {
		db.SetMaxOpenConns(1)
		_, err = db.Exec(schema + alertSchema + draftSchema + subSchema + noteSchema + linkSchema + relearnSchema + notifySchema)
	}
	if err == nil {
		err = errors.Join(addColumn(db, "generations", "decision", "TEXT"), addColumn(db, "alerts", "chosen", "TEXT NOT NULL DEFAULT ''"))
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &Store{db, lock}, nil
}

// addColumn upgrades databases made before a column existed.
func addColumn(db *sql.DB, table, column, typ string) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, column).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + typ)
	return err
}

func (s *Store) Close() error { return errors.Join(s.db.Close(), s.lock.Close()) }

func now() int64 { return time.Now().UnixMilli() }

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// event data must never contain alert text or parser code: events are public.
func event(tx *sql.Tx, run int64, typ string, data map[string]any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO events(run,type,data,at) VALUES(?,?,?,?)`, run, typ, string(b), now())
	return err
}

type Run struct {
	ID                            int64
	Bank, Status, Reason, Samples string
	Config                        []byte
	Best                          int64
}

const runCols = `id,bank,status,reason,samples,config,COALESCE(best,0)`

func scanRun(row *sql.Row) (*Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.Bank, &r.Status, &r.Reason, &r.Samples, &r.Config, &r.Best)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

// Running returns the bank's unfinished run, or nil.
func (s *Store) Running(bank string) (*Run, error) {
	return scanRun(s.db.QueryRow(`SELECT `+runCols+` FROM runs WHERE bank=? AND status='running'`, bank))
}

func (s *Store) Run(id int64) (*Run, error) {
	return scanRun(s.db.QueryRow(`SELECT `+runCols+` FROM runs WHERE id=?`, id))
}

// Runs returns every run, newest first.
func (s *Store) Runs() ([]*Run, error) {
	rows, err := s.db.Query(`SELECT ` + runCols + ` FROM runs ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.Bank, &r.Status, &r.Reason, &r.Samples, &r.Config, &r.Best); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// LastEvent returns the newest event number, or 0.
func (s *Store) LastEvent() (seq int64, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM events`).Scan(&seq)
	return
}

func (s *Store) StartRun(bank, samples string, config any, ancestor string) (*Run, error) {
	cfg, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO runs(bank,config,samples,started) VALUES(?,?,?,?)`, bank, string(cfg), samples, now())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if _, err = tx.Exec(`INSERT INTO generations(run,gen,started) VALUES(?,0,?)`, id, now()); err != nil {
			return err
		}
		if err := event(tx, id, "run_started", map[string]any{"bank": bank}); err != nil {
			return err
		}
		return hatch(tx, &Creature{Run: id, Code: ancestor, Status: "hatched"})
	})
	if err != nil {
		return nil, err
	}
	return s.Run(id)
}

func (s *Store) FinishRun(run int64, status, reason string, best int64) error {
	return s.tx(func(tx *sql.Tx) error {
		var b any
		if best != 0 {
			b = best
		}
		res, err := tx.Exec(`UPDATE runs SET status=?,reason=?,best=?,finished=? WHERE id=? AND status='running'`, status, reason, b, now(), run)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return event(tx, run, "run_finished", map[string]any{"status": status, "reason": reason, "best": best})
	})
}

// Mistake is a train sample a creature got wrong. It is shown to the LLM.
type Mistake struct {
	Text     string          `json:"text"`
	Expected json.RawMessage `json:"expected"`
	Got      json.RawMessage `json:"got,omitempty"`
	Wrong    []string        `json:"wrong"`
	Failure  string          `json:"failure,omitempty"`
}

type Creature struct {
	ID, Run, Parent int64 // Parent 0 means none
	Gen, Slot       int
	Code            string
	Status          string // hatched, scored, or stillborn (no usable code)
	Alive           bool
	Train, Holdout  float64
	Mistakes        []Mistake
	Failures        map[string]int
}

func hatch(tx *sql.Tx, c *Creature) error {
	var parent any
	if c.Parent != 0 {
		parent = c.Parent
	}
	res, err := tx.Exec(`INSERT INTO creatures(run,gen,slot,parent,code,status,alive) VALUES(?,?,?,?,?,?,?)`,
		c.Run, c.Gen, c.Slot, parent, c.Code, c.Status, c.Status != "stillborn")
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return event(tx, c.Run, c.Status, map[string]any{"creature": c.ID, "gen": c.Gen, "slot": c.Slot, "parent": c.Parent, "size": len(c.Code)})
}

func (s *Store) Hatch(c *Creature) error {
	return s.tx(func(tx *sql.Tx) error { return hatch(tx, c) })
}

func (s *Store) SaveScore(c *Creature) error {
	m, err := json.Marshal(c.Mistakes)
	if err != nil {
		return err
	}
	f, err := json.Marshal(c.Failures)
	if err != nil {
		return err
	}
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE creatures SET status='scored',train=?,holdout=?,mistakes=?,failures=? WHERE id=?`,
			c.Train, c.Holdout, string(m), string(f), c.ID)
		if err != nil {
			return err
		}
		return event(tx, c.Run, "scored", map[string]any{"creature": c.ID, "train": c.Train, "holdout": c.Holdout, "failures": c.Failures})
	})
}

// Creatures returns a run's creatures in birth order.
func (s *Store) Creatures(run int64) ([]*Creature, error) {
	rows, err := s.db.Query(`SELECT id,run,gen,slot,COALESCE(parent,0),code,status,alive,train,holdout,mistakes,failures
		FROM creatures WHERE run=? ORDER BY gen,slot`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Creature
	for rows.Next() {
		var c Creature
		var m, f []byte
		if err := rows.Scan(&c.ID, &c.Run, &c.Gen, &c.Slot, &c.Parent, &c.Code, &c.Status, &c.Alive, &c.Train, &c.Holdout, &m, &f); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal(m, &c.Mistakes), json.Unmarshal(f, &c.Failures)); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// Decision is what the scientist chose after a generation, as allowed by the
// engine. It is public.
type Decision struct {
	Action   string `json:"action"` // continue, branch, stop or ask
	Creature int64  `json:"creature,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type Generation struct {
	Gen      int
	Finished bool
	Millis   int64
	Journal  *string
	Decision *Decision
}

func (s *Store) Generations(run int64) ([]Generation, error) {
	rows, err := s.db.Query(`SELECT gen,finished IS NOT NULL,COALESCE(finished-started,0),journal,decision FROM generations WHERE run=? ORDER BY gen`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Generation
	for rows.Next() {
		var g Generation
		var decision *string
		if err := rows.Scan(&g.Gen, &g.Finished, &g.Millis, &g.Journal, &decision); err != nil {
			return nil, err
		}
		if decision != nil {
			if err := json.Unmarshal([]byte(*decision), &g.Decision); err != nil {
				return nil, err
			}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) StartGeneration(run int64, gen int) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT OR IGNORE INTO generations(run,gen,started) VALUES(?,?,?)`, run, gen, now())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		return event(tx, run, "generation_started", map[string]any{"gen": gen})
	})
}

// FinishGeneration records the deaths and closes the generation, once.
func (s *Store) FinishGeneration(run int64, gen int, dead []int64) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE generations SET finished=? WHERE run=? AND gen=? AND finished IS NULL`, now(), run, gen)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		for _, id := range dead {
			if _, err := tx.Exec(`UPDATE creatures SET alive=0 WHERE id=? AND run=?`, id, run); err != nil {
				return err
			}
			if err := event(tx, run, "died", map[string]any{"creature": id, "gen": gen}); err != nil {
				return err
			}
		}
		return event(tx, run, "generation_finished", map[string]any{"gen": gen})
	})
}

// SaveDecision records the decision and notebook entry together, once.
func (s *Store) SaveDecision(run int64, gen int, d Decision, journal string) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE generations SET decision=?,journal=? WHERE run=? AND gen=? AND decision IS NULL`, string(b), journal, run, gen)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if err := event(tx, run, "decision", map[string]any{"gen": gen, "action": d.Action, "creature": d.Creature, "reason": d.Reason}); err != nil || journal == "" {
			return err
		}
		return event(tx, run, "journal", map[string]any{"gen": gen, "text": journal})
	})
}

// BeginCall reserves tokens before a call is made. If finch crashes mid-call the
// reservation stays, so the budget can be overestimated but never overspent.
func (s *Store) BeginCall(run int64, gen, slot int, kind string, reserve, budget int) (id int64, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var used int
		if err := tx.QueryRow(`SELECT COALESCE(SUM(COALESCE(in_tokens+out_tokens,reserved)),0) FROM llm_calls WHERE run=?`, run).Scan(&used); err != nil {
			return err
		}
		if used+reserve > budget {
			return ErrBudget
		}
		res, err := tx.Exec(`INSERT INTO llm_calls(run,gen,slot,kind,reserved,started) VALUES(?,?,?,?,?,?)`, run, gen, slot, kind, reserve, now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// CallDone is what FinishCall records. With Err set and Known false, the
// reservation is kept because the call may have been charged.
type CallDone struct {
	Model   string
	In, Out int
	Err     error
	Known   bool // In and Out are exact
}

func (d CallDone) values() (in, out any, msg string) {
	if d.Err == nil || d.Known {
		in, out = d.In, d.Out
	}
	if d.Err != nil {
		msg = d.Err.Error()
	}
	return
}

func finishCall(tx *sql.Tx, id int64, d CallDone) error {
	in, out, msg := d.values()
	_, err := tx.Exec(`UPDATE llm_calls SET model=?,in_tokens=?,out_tokens=?,error=?,ms=?-started WHERE id=?`, d.Model, in, out, msg, now(), id)
	return err
}

func (s *Store) FinishCall(id int64, d CallDone) error {
	return s.tx(func(tx *sql.Tx) error { return finishCall(tx, id, d) })
}

type Usage struct {
	Model                   string
	Calls, Errors           int
	In, Out, ReservedTokens int
}

func (s *Store) Usage(run int64) ([]Usage, error) {
	rows, err := s.db.Query(`SELECT model,COUNT(*),SUM(error<>''),COALESCE(SUM(in_tokens),0),COALESCE(SUM(out_tokens),0),
		COALESCE(SUM(CASE WHEN in_tokens IS NULL THEN reserved END),0) FROM llm_calls WHERE run=? GROUP BY model ORDER BY model`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		var u Usage
		if err := rows.Scan(&u.Model, &u.Calls, &u.Errors, &u.In, &u.Out, &u.ReservedTokens); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

type Event struct {
	Seq, Run int64
	Type     string
	Data     json.RawMessage
	At       int64
}

// Events returns events after seq, oldest first.
func (s *Store) Events(after int64, limit int) ([]Event, error) {
	rows, err := s.db.Query(`SELECT seq,run,type,data,at FROM events WHERE seq>? ORDER BY seq LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var data string
		if err := rows.Scan(&e.Seq, &e.Run, &e.Type, &data, &e.At); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(data)
		out = append(out, e)
	}
	return out, rows.Err()
}

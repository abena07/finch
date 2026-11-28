// Package web serves the live page and the HTTP API. Alert text never leaves the
// server: responses hold scores, notebook entries, and code from public banks.
package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/abena07/finch/internal/alerts"
	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/evolve"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/notify"
	"github.com/abena07/finch/internal/store"
	"github.com/abena07/finch/internal/teach"
)

//go:embed index.html
var page []byte

//go:embed table.html
var tablePage []byte

//go:embed inbox.html
var inboxPage []byte

// ErrBusy means another run is in progress.
var ErrBusy = errors.New("another run is in progress")

type Server struct {
	Store  *store.Store
	Dir    string                  // sample directory
	Token  string                  // required for everything but the public page
	Start  func(bank string) error // begins a run in the background
	Alerts *alerts.Service
	Teach  *teach.Service

	// Demo marks a copy with made-up data for visitors. DailyTokens, when set,
	// caps how many claude tokens drafts and evolution may start using a day.
	Demo        bool
	DailyTokens int
	Actions     *notify.Signer // checks the buttons on notifications

	// Idle closes a live stream after this long without events, so that an open
	// tab cannot keep the Sprite awake. Default 5 minutes.
	Idle time.Duration
	Poll time.Duration // default 500ms

	streams  chan struct{}
	drafting sync.Mutex
	noting   sync.Mutex
}

func (s *Server) Handler() http.Handler {
	if s.Idle <= 0 {
		s.Idle = 5 * time.Minute
	}
	if s.Poll <= 0 {
		s.Poll = 500 * time.Millisecond
	}
	s.streams = make(chan struct{}, 20)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", html(page))
	mux.HandleFunc("GET /table", html(tablePage))
	mux.HandleFunc("GET /inbox", html(inboxPage)) // holds no data: it asks for the token
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/creatures/{id}", s.creature)
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("POST /evolve/{bank}", s.private(s.evolve))
	mux.HandleFunc("POST /alerts", s.private(s.postAlert))
	mux.HandleFunc("GET /alerts", s.private(s.listAlerts))
	mux.HandleFunc("GET /alerts/{id}", s.private(s.getAlert))
	mux.HandleFunc("PUT /alerts/{id}", s.private(s.moveAlert))
	mux.HandleFunc("DELETE /alerts/{id}", s.private(s.deleteAlert))
	mux.HandleFunc("GET /subscriptions", s.private(s.subscriptions))
	mux.HandleFunc("GET /changes", s.private(s.changes))
	mux.HandleFunc("GET /report", s.private(s.report))
	mux.HandleFunc("GET /act/{ticket}", s.actPage) // signed, so no token is needed
	mux.HandleFunc("POST /act/{ticket}", s.actPage)
	mux.HandleFunc("GET /links", s.private(s.listLinks))
	mux.HandleFunc("GET /notifications", s.private(s.listNotifications))
	mux.HandleFunc("GET /links/{id}/shot", s.private(s.linkShot))
	if s.Demo {
		mux.HandleFunc("GET /test/scam", s.testScamPage)
	}
	mux.HandleFunc("POST /report/note", s.private(s.note))
	mux.HandleFunc("PUT /subscriptions", s.private(s.cancelSubscription))
	mux.HandleFunc("GET /drafts", s.private(s.listDrafts))
	mux.HandleFunc("POST /drafts", s.private(s.postDraft))
	mux.HandleFunc("POST /drafts/{id}/approve", s.private(s.approveDraft))
	mux.HandleFunc("DELETE /drafts/{id}", s.private(s.deleteDraft))
	mux.HandleFunc("POST /suggest", s.private(s.suggest))
	mux.HandleFunc("PUT /senders", s.private(s.putSender))
	mux.HandleFunc("GET /accounts", s.private(s.accounts))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})
}

func html(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	log.Print("web: ", err) // details stay in the log
	reply(w, http.StatusInternalServerError, map[string]string{"error": "something went wrong"})
}

type bankView struct {
	Name    string    `json:"name"`
	Train   int       `json:"train"`
	Holdout int       `json:"holdout"`
	Alerts  int       `json:"alerts"`
	Ready   bool      `json:"ready"` // has a parser that reached its target
	Runs    []runView `json:"runs"`
	// Naturalist is its latest decision about a change in wording. Only the
	// decision is public: its reason was written after reading private texts.
	Naturalist *publicDecision `json:"naturalist,omitempty"`
}

type publicDecision struct {
	Decision string `json:"decision"`
	Created  int64  `json:"created"`
}

type runView struct {
	ID          int64          `json:"id"`
	Status      string         `json:"status"`
	Reason      string         `json:"reason"`
	Best        int64          `json:"best"`
	Target      float64        `json:"target"`
	Fake        bool           `json:"fake"` // used the fake llm, so its scores mean nothing
	Tokens      int            `json:"tokens"`
	CostUSD     float64        `json:"cost_usd"`
	Generations []genView      `json:"generations"`
	Creatures   []creatureView `json:"creatures"`
}

type genView struct {
	Gen      int             `json:"gen"`
	Finished bool            `json:"finished"`
	Millis   int64           `json:"ms"`
	Journal  string          `json:"journal"`
	Decision *store.Decision `json:"decision"`
}

type creatureView struct {
	ID       int64          `json:"id"`
	Parent   int64          `json:"parent"`
	Gen      int            `json:"gen"`
	Slot     int            `json:"slot"`
	Status   string         `json:"status"`
	Alive    bool           `json:"alive"`
	Train    float64        `json:"train"`
	Holdout  float64        `json:"holdout"`
	Failures map[string]int `json:"failures"`
	Size     int            `json:"size"`
}

func (s *Server) state(w http.ResponseWriter, _ *http.Request) {
	v, err := s.view()
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, v)
}

func (s *Server) view() (any, error) {
	// Read the event number first: a change during the read is then sent again
	// by the stream rather than missed.
	seq, err := s.Store.LastEvent()
	if err != nil {
		return nil, err
	}
	names, err := dataset.Banks(s.Dir)
	if err != nil {
		return nil, err
	}
	runs, err := s.Store.Runs()
	if err != nil {
		return nil, err
	}
	counts, err := s.Store.AlertCounts()
	if err != nil {
		return nil, err
	}
	byBank := map[string][]runView{}
	for _, r := range runs {
		rv, err := s.run(r)
		if err != nil {
			return nil, err
		}
		byBank[r.Bank] = append(byBank[r.Bank], rv)
	}
	banks := []bankView{}
	for _, name := range names {
		b, err := dataset.Load(s.Dir, name)
		if err != nil {
			return nil, err
		}
		bv := bankView{Name: name, Alerts: counts[name], Runs: byBank[name]}
		p, err := s.Store.Parser(name)
		if err != nil {
			return nil, err
		}
		bv.Ready = p != nil
		if r, err := s.Store.LastRelearn(name, time.Now().Add(-7*24*time.Hour)); err != nil {
			return nil, err
		} else if r != nil {
			bv.Naturalist = &publicDecision{r.Decision, r.Created}
		}
		for _, sample := range b.Samples {
			if sample.Holdout {
				bv.Holdout++
			} else {
				bv.Train++
			}
		}
		banks = append(banks, bv)
	}
	return map[string]any{"seq": seq, "banks": banks, "unknown_alerts": counts[""], "demo": s.Demo}, nil
}

func (s *Server) run(r *store.Run) (runView, error) {
	var cfg evolve.Config
	if err := json.Unmarshal(r.Config, &cfg); err != nil {
		return runView{}, err
	}
	rv := runView{ID: r.ID, Status: r.Status, Reason: r.Reason, Best: r.Best, Target: cfg.Target}
	usage, err := s.Store.Usage(r.ID)
	if err != nil {
		return rv, err
	}
	for _, u := range usage {
		rv.Fake = rv.Fake || u.Model == "fake"
		rv.Tokens += u.In + u.Out
		rv.CostUSD += llm.CostUSD(u.Model, u.In, u.Out)
	}
	gens, err := s.Store.Generations(r.ID)
	if err != nil {
		return rv, err
	}
	for _, g := range gens {
		gv := genView{Gen: g.Gen, Finished: g.Finished, Millis: g.Millis, Decision: g.Decision}
		if g.Journal != nil {
			gv.Journal = *g.Journal
		}
		rv.Generations = append(rv.Generations, gv)
	}
	cs, err := s.Store.Creatures(r.ID)
	if err != nil {
		return rv, err
	}
	for _, c := range cs {
		rv.Creatures = append(rv.Creatures, creatureView{c.ID, c.Parent, c.Gen, c.Slot, c.Status, c.Alive, c.Train, c.Holdout, c.Failures, len(c.Code)})
	}
	return rv, nil
}

// publicCode reports whether a run's code may be shown: its bank has no private
// samples, and the run used exactly the samples that are public now. Evolved code
// can contain text copied from the samples it saw.
func (s *Server) publicCode(r *store.Run) bool {
	b, err := dataset.Load(s.Dir, r.Bank)
	if err != nil {
		return false
	}
	for _, sample := range b.Samples {
		if sample.Private {
			return false
		}
	}
	hash, err := evolve.SampleHash(b)
	return err == nil && hash == r.Samples
}

func (s *Server) creature(w http.ResponseWriter, req *http.Request) {
	id, err := strconv.ParseInt(req.PathValue("id"), 10, 64)
	if err != nil {
		reply(w, http.StatusNotFound, map[string]string{"error": "no such finch"})
		return
	}
	runs, err := s.Store.Runs()
	if err != nil {
		fail(w, err)
		return
	}
	for _, r := range runs {
		cs, err := s.Store.Creatures(r.ID)
		if err != nil {
			fail(w, err)
			return
		}
		code := map[int64]string{}
		for _, c := range cs {
			code[c.ID] = c.Code
		}
		for _, c := range cs {
			if c.ID != id {
				continue
			}
			if !s.publicCode(r) {
				reply(w, http.StatusOK, map[string]any{"id": id, "hidden": true})
				return
			}
			reply(w, http.StatusOK, map[string]any{"id": id, "parent": c.Parent, "code": c.Code, "parent_code": code[c.Parent]})
			return
		}
	}
	reply(w, http.StatusNotFound, map[string]string{"error": "no such finch"})
}

// events streams the event log. It resumes after Last-Event-ID, or ?after=N.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	from := r.Header.Get("Last-Event-ID")
	if from == "" {
		from = r.URL.Query().Get("after")
	}
	var seq int64
	if from != "" {
		var err error
		if seq, err = strconv.ParseInt(from, 10, 64); err != nil || seq < 0 {
			reply(w, http.StatusBadRequest, map[string]string{"error": "bad event number"})
			return
		}
	}
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		reply(w, http.StatusServiceUnavailable, map[string]string{"error": "too many viewers"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	out := http.NewResponseController(w)
	send := func(format string, args ...any) bool {
		_ = out.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return out.Flush() == nil
	}
	if !send(": hello\n\n") {
		return
	}
	last, beat := time.Now(), time.Now()
	tick := time.NewTicker(s.Poll)
	defer tick.Stop()
	for {
		evs, err := s.Store.Events(seq, 200)
		if err != nil {
			log.Print("events: ", err)
			return
		}
		for _, e := range evs {
			data, err := json.Marshal(map[string]any{"run": e.Run, "type": e.Type, "at": e.At, "data": e.Data})
			if err != nil || !send("id: %d\ndata: %s\n\n", e.Seq, data) {
				return
			}
			seq, last, beat = e.Seq, time.Now(), time.Now()
		}
		if time.Since(last) > s.Idle {
			send("event: idle\ndata: {}\n\n")
			return
		}
		if time.Since(beat) > 15*time.Second {
			if !send(": beat\n\n") {
				return
			}
			beat = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) evolve(w http.ResponseWriter, r *http.Request) {
	bank := r.PathValue("bank")
	if _, err := dataset.Load(s.Dir, bank); err != nil {
		reply(w, http.StatusNotFound, map[string]string{"error": "no such bank"})
		return
	}
	if s.spent(w) {
		return
	}
	switch err := s.Start(bank); {
	case errors.Is(err, ErrBusy):
		reply(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		fail(w, err)
	default:
		reply(w, http.StatusAccepted, map[string]string{"status": "started"})
	}
}

// spent refuses work that calls claude once today's tokens are used up, and
// reports whether it did.
func (s *Server) spent(w http.ResponseWriter) bool {
	if s.DailyTokens <= 0 {
		return false
	}
	used, err := s.Store.TokensSince(time.Now().Add(-24 * time.Hour))
	if err != nil {
		fail(w, err)
		return true
	}
	if used < s.DailyTokens {
		return false
	}
	reply(w, http.StatusTooManyRequests, map[string]string{"error": "today's claude allowance is used up. reading texts still works. try teaching again tomorrow"})
	return true
}

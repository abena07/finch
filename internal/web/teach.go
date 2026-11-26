package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/teach"
)

func (s *Server) teachFail(w http.ResponseWriter, err error) {
	if errors.Is(err, teach.ErrInput) {
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	fail(w, err)
}

func (s *Server) listDrafts(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Store.ReadyDrafts()
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

func (s *Server) postDraft(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bank   string
		Alerts []int64
	}
	if !body(w, r, &in) {
		return
	}
	if s.spent(w) {
		return
	}
	// One at a time, so a double click cannot pay twice.
	if !s.drafting.TryLock() {
		reply(w, http.StatusConflict, map[string]string{"error": "already drafting"})
		return
	}
	defer s.drafting.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	d, err := s.Teach.Draft(ctx, in.Bank, in.Alerts)
	if err != nil {
		s.teachFail(w, err)
		return
	}
	reply(w, http.StatusOK, d)
}

func (s *Server) approveDraft(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Answers map[int64]dataset.Transaction
	}
	if !bodyMax(w, r, &in, 64<<10) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	bank, err := s.Teach.Approve(id, in.Answers)
	if err != nil {
		s.teachFail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]string{"bank": bank})
}

func (s *Server) deleteDraft(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.Store.CloseDraft(id, "discarded"); err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]string{"status": "discarded"})
}

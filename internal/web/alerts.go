package web

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/abena07/finch/internal/alerts"
	"github.com/abena07/finch/internal/dataset"
)

const maxAlert = 8 << 10

// private wraps a handler that needs the API token.
func (s *Server) private(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Token == "" {
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "FINCH_API_TOKEN is not set"})
			return
		}
		// A private Sprite URL may use Authorization for itself, so there is a
		// header of our own too.
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if own := r.Header.Get("X-Finch-Token"); own != "" {
			got, ok = own, true
		}
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
			reply(w, http.StatusUnauthorized, map[string]string{"error": "missing or wrong token"})
			return
		}
		h(w, r)
	}
}

func body(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAlert))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "expected a small json object"})
		return false
	}
	return true
}

func (s *Server) postAlert(w http.ResponseWriter, r *http.Request) {
	var in struct{ Text, Sender string }
	if !body(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "text is empty"})
		return
	}
	a, dup, err := s.Alerts.Add(in.Sender, in.Text)
	if err != nil {
		fail(w, err)
		return
	}
	status := a.Status
	if dup {
		status = "duplicate"
	}
	reply(w, http.StatusAccepted, map[string]any{"id": a.ID, "status": status})
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Alerts(r.URL.Query().Get("status"), 1000)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		reply(w, http.StatusNotFound, map[string]string{"error": "no such alert"})
		return
	}
	a, err := s.Store.Alert(id)
	if err != nil {
		fail(w, err)
		return
	}
	if a == nil {
		reply(w, http.StatusNotFound, map[string]string{"error": "no such alert"})
		return
	}
	reply(w, http.StatusOK, a)
}

func (s *Server) putSender(w http.ResponseWriter, r *http.Request) {
	var in struct{ Sender, Bank string }
	if !body(w, r, &in) {
		return
	}
	if alerts.Normal(in.Sender) == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "sender is empty"})
		return
	}
	if _, err := dataset.Load(s.Dir, in.Bank); err != nil {
		reply(w, http.StatusNotFound, map[string]string{"error": "no such bank"})
		return
	}
	if err := s.Store.SetSender(alerts.Normal(in.Sender), in.Bank); err != nil {
		fail(w, err)
		return
	}
	s.Alerts.Wake()
	reply(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) accounts(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Alerts.Accounts()
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

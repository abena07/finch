package web

import (
	stdhtml "html"
	"net/http"
	"time"

	"github.com/abena07/finch/internal/notify"
)

var labels = map[string]string{notify.Fine: "that's fine", notify.Cancel: "i cancelled this"}

// actPage answers a button from a notification. Opening the link only shows a
// confirm page, so a link preview can't press it; the ntfy app posts directly.
func (s *Server) actPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	if s.Actions == nil {
		http.NotFound(w, r)
		return
	}
	t, err := s.Actions.Read(r.PathValue("ticket"), time.Now())
	if err != nil {
		actReply(w, http.StatusForbidden, err.Error(), "")
		return
	}
	if r.Method == http.MethodGet {
		actReply(w, http.StatusOK, "confirm: "+labels[t.A]+"?", `<form method="post"><button>`+stdhtml.EscapeString(labels[t.A])+`</button></form>`)
		return
	}
	first, err := s.Store.Answer(t.N, t.A)
	if err != nil {
		fail(w, err)
		return
	}
	if !first {
		actReply(w, http.StatusOK, "already answered. nothing changed.", "")
		return
	}
	if t.A == notify.Cancel {
		if err := s.Store.SetCancelled(t.K, time.Now(), true); err != nil {
			fail(w, err)
			return
		}
		actReply(w, http.StatusOK, "done: marked as cancelled. finch will warn you if it charges again.", "")
		return
	}
	actReply(w, http.StatusOK, "done: noted as fine.", "")
}

func actReply(w http.ResponseWriter, status int, msg, form string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>finch</title>
<style>body{font-family:Georgia,serif;background:#14141f;color:#f4f0e6;max-width:420px;margin:15vh auto;padding:0 16px}button{font:inherit;padding:10px 18px;background:#f4f0e6;color:#14141f;border:0;cursor:pointer}</style>
<h1>finch</h1><p>` + stdhtml.EscapeString(msg) + `</p>` + form))
}

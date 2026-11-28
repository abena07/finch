package web

import (
	"net/http"
	"strconv"
)

func (s *Server) listLinks(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Store.Links(30)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

func (s *Server) linkShot(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	b, err := s.Store.LinkShot(id)
	if err != nil {
		fail(w, err)
		return
	}
	if b == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(b)
}

// testScam is a made-up scam page for the demo, so visitors can watch the scout
// catch one without anyone visiting a real one. It is clearly labelled, uses an
// invented brand and sends nothing anywhere.
const testScam = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>sample wallet · confirm your account</title>
<style>body{font-family:system-ui,sans-serif;margin:0;background:#fff5d6;color:#222}main{max-width:360px;margin:auto;padding:24px}
.test{background:#222;color:#fff;padding:8px 12px;font-size:13px}h1{font-size:22px}label{display:block;margin:14px 0 4px}
input{width:100%;padding:10px;font-size:16px;box-sizing:border-box}button{margin-top:16px;width:100%;padding:12px;font-size:16px;background:#e0533d;color:#fff;border:0}</style>
<div class="test">test page from finch's demo. not a real wallet. it sends nothing anywhere.</div>
<main><h1>sample wallet</h1><p>your account is on hold. confirm your details within 24 hours to avoid losing your balance.</p>
<form onsubmit="return false"><label for="phone">phone number</label><input id="phone" name="phone" inputmode="tel">
<label for="pin">wallet pin</label><input id="pin" name="pin" type="password" inputmode="numeric" autocomplete="off">
<button>confirm</button></form></main></html>`

func (s *Server) testScamPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Write([]byte(testScam))
}

func (s *Server) listNotifications(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Store.Notifications(20)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abena07/finch/internal/alerts"
	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/evolve"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/notify"
	"github.com/abena07/finch/internal/store"
	"github.com/abena07/finch/internal/teach"
)

const samples = `[{"text":"ALERTTEXT one","expected":{"is_transaction":false}},{"text":"ALERTTEXT two","holdout":true,"expected":{"is_transaction":false}}]`

type fixture struct {
	*httptest.Server
	st      *store.Store
	app     *Server
	started []string
	err     error
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	for _, p := range []string{"open-bank.json", "private/secret-bank.json"} {
		p = filepath.Join(dir, p)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(samples), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{st: st}
	for _, name := range []string{"open-bank", "secret-bank"} {
		b, err := dataset.Load(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		hash, _ := evolve.SampleHash(b)
		run, err := st.StartRun(name, hash, evolve.DefaultConfig(), "CODE of "+name)
		if err != nil {
			t.Fatal(err)
		}
		cs, _ := st.Creatures(run.ID)
		cs[0].Train, cs[0].Mistakes = 0.5, []store.Mistake{{Text: "ALERTTEXT one", Expected: []byte("{}")}}
		if err := st.SaveScore(cs[0]); err != nil {
			t.Fatal(err)
		}
	}
	f.app = &Server{Store: st, Dir: dir, Token: "made-up", Poll: 5 * time.Millisecond, Idle: 200 * time.Millisecond,
		Start: func(b string) error { f.started = append(f.started, b); return f.err }}
	f.app.Alerts = alerts.New(st, nil, nil)
	f.Server = httptest.NewServer(f.app.Handler())
	t.Cleanup(func() { f.Close(); st.Close() })
	return f
}

func (f *fixture) get(t *testing.T, path string) (int, string) {
	t.Helper()
	res, err := http.Get(f.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestNoAlertTextAnywhere(t *testing.T) {
	f := setup(t)
	for _, p := range []string{"/", "/api/state", "/api/creatures/1", "/api/creatures/2", "/events"} {
		code, body := f.get(t, p)
		if code != 200 || strings.Contains(body, "ALERTTEXT") {
			t.Errorf("%s: %d, leaks alerts: %t", p, code, strings.Contains(body, "ALERTTEXT"))
		}
	}
}

func TestCodeOfPrivateBanksIsHidden(t *testing.T) {
	f := setup(t)
	if _, b := f.get(t, "/api/creatures/1"); !strings.Contains(b, "CODE of open-bank") {
		t.Errorf("public code missing: %s", b)
	}
	if _, b := f.get(t, "/api/creatures/2"); strings.Contains(b, "CODE") || !strings.Contains(b, `"hidden":true`) {
		t.Errorf("private code shown: %s", b)
	}
	// Once the private file is gone, the run no longer matches what is public.
	if err := os.Rename(filepath.Join(f.app.Dir, "private/secret-bank.json"), filepath.Join(f.app.Dir, "private/x.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.app.Dir, "secret-bank.json"), []byte(`[{"text":"made up","expected":{"is_transaction":false}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, b := f.get(t, "/api/creatures/2"); strings.Contains(b, "CODE") {
		t.Errorf("private code shown after samples changed: %s", b)
	}
	if code, _ := f.get(t, "/api/creatures/99"); code != 404 {
		t.Errorf("unknown finch: %d", code)
	}
}

func TestEventsResumeThenGoIdle(t *testing.T) {
	f := setup(t)
	read := func(header, query string) (ids []string, idle bool) {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", f.URL+"/events"+query, nil)
		if header != "" {
			req.Header.Set("Last-Event-ID", header)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			if id, ok := strings.CutPrefix(sc.Text(), "id: "); ok {
				ids = append(ids, id)
			}
			idle = idle || sc.Text() == "event: idle"
		}
		return
	}
	last, _ := f.st.LastEvent()
	all, idle := read("", "")
	if int64(len(all)) != last || !idle {
		t.Errorf("%v of %d events, idle %t", all, last, idle)
	}
	// A reconnecting browser sends the header, which must win over the query.
	if rest, _ := read("2", "?after=0"); int64(len(rest)) != last-2 || rest[0] != "3" {
		t.Errorf("resumed with %v", rest)
	}
	if code, _ := f.get(t, "/events?after=x"); code != 400 {
		t.Errorf("bad number: %d", code)
	}
}

func TestEvolveNeedsToken(t *testing.T) {
	f := setup(t)
	post := func(bank, auth string) int {
		req, _ := http.NewRequest("POST", f.URL+"/evolve/"+bank, nil)
		req.Header.Set("Authorization", auth)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, auth := range []string{"", "made-up", "Bearer wrong", "Bearer "} {
		if c := post("open-bank", auth); c != 401 {
			t.Errorf("%q: %d", auth, c)
		}
	}
	if c := post("no-bank", "Bearer made-up"); c != 404 {
		t.Errorf("unknown bank: %d", c)
	}
	if len(f.started) != 0 {
		t.Fatal("started without permission")
	}
	if c := post("open-bank", "Bearer made-up"); c != 202 || len(f.started) != 1 {
		t.Errorf("start: %d %v", c, f.started)
	}
	f.err = ErrBusy
	if c := post("open-bank", "Bearer made-up"); c != 409 {
		t.Errorf("busy: %d", c)
	}
	f.app.Token = ""
	if c := post("open-bank", "Bearer "); c != 503 {
		t.Errorf("no token configured: %d", c)
	}
}

func TestAlertEndpoints(t *testing.T) {
	f := setup(t)
	call := func(method, path, auth, in string) (int, string) {
		req, _ := http.NewRequest(method, f.URL+path, strings.NewReader(in))
		req.Header.Set("Authorization", auth)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for _, e := range [][2]string{{"POST", "/alerts"}, {"GET", "/alerts"}, {"GET", "/alerts/1"}, {"PUT", "/senders"}, {"GET", "/accounts"}, {"PUT", "/alerts/1"}, {"DELETE", "/alerts/1"}, {"POST", "/suggest"}, {"GET", "/drafts"}, {"POST", "/drafts"}, {"POST", "/drafts/1/approve"}, {"DELETE", "/drafts/1"}, {"GET", "/subscriptions"}, {"PUT", "/subscriptions"}} {
		if c, _ := call(e[0], e[1], "Bearer wrong", "{}"); c != 401 {
			t.Errorf("%v without token: %d", e, c)
		}
	}
	const ok = "Bearer made-up"
	for in, want := range map[string]int{`{"text":" "}`: 400, `nope`: 400, `{"text":"x","extra":1}`: 400,
		`{"text":"made-up"}`: 400, `{"text":" 0123456789abcdef0123456789abcdef "}`: 400,
		`{"text":"` + strings.Repeat("x", 9000) + `"}`: 400, `{"text":"SECRETALERT","sender":" My  BANK "}`: 202} {
		if c, b := call("POST", "/alerts", ok, in); c != want {
			t.Errorf("%.30s: %d %s", in, c, b)
		}
	}
	if _, b := call("POST", "/alerts", ok, `{"text":"SECRETALERT","sender":"my bank"}`); !strings.Contains(b, "duplicate") {
		t.Errorf("repeat: %s", b)
	}
	if _, b := call("GET", "/alerts/1", ok, ""); !strings.Contains(b, "SECRETALERT") {
		t.Error(b)
	}
	if c, _ := call("PUT", "/senders", ok, `{"sender":"my bank","bank":"no-bank"}`); c != 404 {
		t.Errorf("unknown bank: %d", c)
	}
	if c, _ := call("PUT", "/senders", ok, `{"sender":"my bank","bank":"open-bank"}`); c != 200 {
		t.Errorf("sender: %d", c)
	}
	for tok, want := range map[string]int{"made-up": 200, "wrong": 401} {
		req, _ := http.NewRequest("GET", f.URL+"/alerts", nil)
		req.Header.Set("X-Finch-Token", tok)
		req.Header.Set("Authorization", "Bearer someone else's")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("own header %q: %d", tok, res.StatusCode)
		}
	}
	for _, p := range []string{"/", "/table", "/inbox", "/api/state", "/events"} {
		if _, b := f.get(t, p); strings.Contains(b, "SECRETALERT") || strings.Contains(b, "my bank") {
			t.Errorf("%s leaks an alert", p)
		}
	}
}

func TestFakeRunsAreLabelled(t *testing.T) {
	f := setup(t)
	id, err := f.st.BeginCall(1, 1, 0, "mutate", 10, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.FinishCall(id, store.CallDone{Model: "fake", In: 1, Out: 1}); err != nil {
		t.Fatal(err)
	}
	if _, b := f.get(t, "/api/state"); strings.Count(b, `"fake":true`) != 1 {
		t.Error(b)
	}
}

func TestStateIsValid(t *testing.T) {
	f := setup(t)
	_, body := f.get(t, "/api/state")
	var v struct {
		Seq   int64
		Banks []struct {
			Name           string
			Train, Holdout int
			Runs           []struct{ Creatures []struct{ Train float64 } }
		}
	}
	if err := json.Unmarshal([]byte(body), &v); err != nil || v.Seq == 0 || len(v.Banks) != 2 {
		t.Fatalf("%v %s", err, body)
	}
	if b := v.Banks[0]; b.Train != 1 || b.Holdout != 1 || b.Runs[0].Creatures[0].Train != 0.5 {
		t.Errorf("%+v", b)
	}
}

func TestDailyClaudeAllowance(t *testing.T) {
	f := setup(t)
	f.app.Demo, f.app.DailyTokens = true, 1000
	evolve := func() int {
		t.Helper()
		req, _ := http.NewRequest("POST", f.URL+"/evolve/open-bank", nil)
		req.Header.Set("Authorization", "Bearer made-up")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := evolve(); c != 202 {
		t.Fatalf("under the allowance: %d", c)
	}
	if err := f.st.AddDraft(&store.Draft{Bank: "x", Samples: []byte("[]"), In: 900, Out: 200}); err != nil {
		t.Fatal(err)
	}
	if c := evolve(); c != 429 || len(f.started) != 1 {
		t.Fatalf("over the allowance: %d %v", c, f.started)
	}
	if _, body := f.get(t, "/api/state"); !strings.Contains(body, `"demo":true`) {
		t.Error("the page must know it is a demo")
	}
}

type noteLLM struct {
	calls  int
	prompt string
}

func (n *noteLLM) Complete(_ context.Context, r llm.Request) (llm.Response, error) {
	n.calls++
	n.prompt = r.Prompt
	return llm.Response{Text: "  a quiet month in the field.  ", Model: "m", InTokens: 10, OutTokens: 5}, nil
}

func TestNaturalistNote(t *testing.T) {
	f := setup(t)
	c := &noteLLM{}
	f.app.Teach = &teach.Service{Store: f.st, LLM: c, Alerts: f.app.Alerts}
	a, _, err := f.app.Alerts.Add("x", "SECRET TEXT")
	if err != nil {
		t.Fatal(err)
	}
	a.Bank, a.Status, a.Parsed = "open-bank", store.Parsed, []byte(`{"is_transaction":true,"amount":12,"currency":"GHS","direction":"debit","counterparty":"SHOP","date":"2026-11-02"}`)
	if err := f.st.FinishAlert(a); err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, f.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer made-up")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if c, body := do("GET", "/report?month=2026-11", ""); c != 200 || !strings.Contains(body, `"out":12`) {
		t.Fatal(c, body)
	}
	for range 2 {
		if c, body := do("POST", "/report/note", `{"month":"2026-11","currency":"GHS"}`); c != 200 || !strings.Contains(body, `"note":"a quiet month in the field."`) {
			t.Fatal(c, body)
		}
	}
	if c.calls != 1 {
		t.Errorf("a note is written once: %d calls", c.calls)
	}
	if strings.Contains(c.prompt, "SECRET") || !strings.Contains(c.prompt, "SHOP") {
		t.Errorf("claude gets the sums, never the text: %s", c.prompt)
	}
	if code, _ := do("POST", "/report/note", `{"month":"2026-13","currency":"GHS"}`); code != 400 {
		t.Error(code)
	}
	if _, body := do("GET", "/report?month=2026-11", ""); !strings.Contains(body, "a quiet month") {
		t.Error("the report carries its note")
	}
}

func TestPagesAreWhole(t *testing.T) {
	f := setup(t)
	for path, marker := range map[string]string{"/": "field notebook", "/table": "the banks", "/inbox": `id="app"`} {
		code, body := f.get(t, path)
		if code != 200 || len(body) < 5000 || !strings.Contains(body, marker) || !strings.Contains(body, "</html>") && !strings.Contains(body, "</body>") {
			t.Errorf("%s: %d, %d bytes", path, code, len(body))
		}
	}
}

func TestNotificationButtons(t *testing.T) {
	f := setup(t)
	f.app.Actions = notify.NewSigner("made-up")
	n := &store.Notification{Key: "b|GHS|gym|charged_twice|2026-11-20", Title: "finch · GYM charged twice", Body: "120.00 GHS on 2026-11-20."}
	if ok, err := f.st.AddNotification(n); !ok || err != nil {
		t.Fatal(ok, err)
	}
	ticket := func(a, key string, life time.Duration) string {
		return "/act/" + f.app.Actions.Make(notify.Ticket{N: n.ID, A: a, K: key, X: time.Now().Add(life).Unix()})
	}
	post := func(path string) (int, string) {
		t.Helper()
		res, err := http.Post(f.URL+path, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	cancel := ticket(notify.Cancel, "b|GHS|gym", time.Hour)
	if code, body := f.get(t, cancel); code != 200 || !strings.Contains(body, `<form method="post">`) {
		t.Fatal(code, body)
	}
	if c, _ := f.st.Cancelled(); len(c) != 0 {
		t.Fatal("opening the link must not act, so link previews can't press it")
	}
	if code, body := post(cancel); code != 200 || !strings.Contains(body, "marked as cancelled") {
		t.Fatal(code, body)
	}
	if c, _ := f.st.Cancelled(); len(c) != 1 {
		t.Fatalf("i cancelled this marks it cancelled: %v", c)
	}
	if _, body := post(ticket(notify.Fine, "", time.Hour)); !strings.Contains(body, "already answered") {
		t.Error("one answer per notification")
	}
	if list, _ := f.st.Notifications(5); list[0].Answer != notify.Cancel {
		t.Errorf("%+v", list[0])
	}
	if code, _ := post(ticket(notify.Fine, "", -time.Hour)); code != 403 {
		t.Error("an expired button is refused")
	}
	if code, _ := post("/act/not-a-ticket"); code != 403 {
		t.Error("a made-up button is refused")
	}
}

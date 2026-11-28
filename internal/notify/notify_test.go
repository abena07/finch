package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abena07/finch/internal/alerts"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/store"
)

type got struct {
	path, title, ctype, body string
}

func catcher(t *testing.T) (*httptest.Server, *[]got) {
	t.Helper()
	var seen []got
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, got{r.URL.Path, r.Header.Get("Title"), r.Header.Get("Content-Type"), string(b)})
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestFormats(t *testing.T) {
	srv, seen := catcher(t)
	client := srv.Client()
	client.Transport = rewriteTLS{srv, client.Transport}
	for _, to := range []string{"https://ntfy.sh/finch-topic", "https://discord.com/api/webhooks/1/x", "https://hooks.slack.com/services/x"} {
		if err := (&Sender{URL: to, Client: client}).Send(context.Background(), "finch · GYM charged twice", "120.00 GHS on 2026-11-20."); err != nil {
			t.Fatal(to, err)
		}
	}
	s := *seen
	if s[0].title != "finch · GYM charged twice" || s[0].body != "120.00 GHS on 2026-11-20." {
		t.Errorf("ntfy: %+v", s[0])
	}
	var d map[string]string
	if json.Unmarshal([]byte(s[1].body), &d) != nil || !strings.Contains(d["content"], "GYM charged twice") {
		t.Errorf("discord: %+v", s[1])
	}
	if json.Unmarshal([]byte(s[2].body), &d) != nil || !strings.Contains(d["text"], "120.00 GHS") {
		t.Errorf("slack: %+v", s[2])
	}
	if Valid("http://ntfy.sh/x") == nil || Valid("ntfy.sh/x") == nil || Valid("https://ntfy.sh/x") != nil {
		t.Error("only https addresses")
	}
}

// rewriteTLS sends every request to the test server while keeping its path.
type rewriteTLS struct {
	srv  *httptest.Server
	base http.RoundTripper
}

func (r rewriteTLS) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "https", strings.TrimPrefix(r.srv.URL, "https://")
	return r.base.RoundTrip(req)
}

// echo treats each alert's text as the parser's output.
type echo struct{}

func (echo) Run(_ context.Context, _ []byte, texts []string) ([]runner.Output, error) {
	return []runner.Output{{Stdout: []byte(texts[0])}}, nil
}

type naturalist struct {
	prompts []string
}

func (n *naturalist) Complete(_ context.Context, r llm.Request) (llm.Response, error) {
	n.prompts = append(n.prompts, r.Prompt)
	return llm.Response{Text: "the gym came calling twice this month.", InTokens: 5, OutTokens: 5}, nil
}

func TestWatcher(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	in := alerts.New(st, echo{}, nil)
	in.Now = func() time.Time { return now }
	run, _ := st.StartRun("b", "h", struct{}{}, "code")
	cs, _ := st.Creatures(run.ID)
	if err := st.FinishRun(run.ID, "done", "target", cs[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSender("mybank", "b"); err != nil {
		t.Fatal(err)
	}
	charge := func(who, date string, amount float64) {
		b, _ := json.Marshal(map[string]any{"is_transaction": true, "amount": amount, "currency": "GHS", "direction": "debit", "counterparty": who, "date": date, "memo": "SECRET " + date})
		if _, _, err := in.Add("MyBank", string(b)); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"2026-08-01", "2026-09-01", "2026-10-01", "2026-10-05", "2026-11-01", "2026-11-04"} {
		charge("GYM", d, 120) // twice in early october: too old to tell. twice in november: fresh
	}
	ctx := context.Background()
	in.Wake()
	// read everything with the echo parser
	go in.Work(ctx)
	for i := 0; i < 200; i++ {
		if p, _ := st.Alerts(store.Pending, 10); len(p) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	srv, seen := catcher(t)
	client := srv.Client()
	client.Transport = rewriteTLS{srv, client.Transport}
	n := &naturalist{}
	w := &Watcher{Alerts: in, Store: st, LLM: n, Send: &Sender{URL: "https://ntfy.sh/finch-topic", Client: client}, Now: func() time.Time { return now }}
	w.Check(ctx)
	w.Check(ctx)
	if len(*seen) != 1 {
		t.Fatalf("one fresh change, told once: %+v", *seen)
	}
	g := (*seen)[0]
	if g.title != "finch · GYM charged twice" || !strings.Contains(g.body, "120.00 GHS on 2026-11-04") || !strings.Contains(g.body, "the naturalist: the gym came calling") {
		t.Errorf("%+v", g)
	}
	if len(n.prompts) != 1 || strings.Contains(n.prompts[0], "SECRET") || !strings.Contains(n.prompts[0], "GYM") {
		t.Errorf("the naturalist sees sums, never texts: %q", n.prompts)
	}
	list, _ := st.Notifications(10)
	if len(list) != 1 || !list[0].Sent {
		t.Fatalf("%+v", list)
	}
	// over the allowance, and with nowhere to send: recorded, without a line
	charge("GYM", "2026-11-08", 120)
	for i := 0; i < 200; i++ {
		if p, _ := st.Alerts(store.Pending, 10); len(p) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	w2 := &Watcher{Alerts: in, Store: st, LLM: n, Allowed: func() bool { return false }, Now: func() time.Time { return now }}
	w2.Check(ctx)
	list, _ = st.Notifications(10)
	if len(list) != 2 || list[0].Sent || strings.Contains(list[0].Body, "naturalist") || len(n.prompts) != 1 {
		t.Fatalf("no claude over the allowance, and nothing sent without an address: %+v %d", list[0], len(n.prompts))
	}
}

func TestTickets(t *testing.T) {
	s, now := NewSigner("made-up"), time.Unix(1_800_000_000, 0)
	tok := s.Make(Ticket{N: 7, A: Cancel, K: "b|GHS|gym", X: now.Add(time.Hour).Unix()})
	if got, err := s.Read(tok, now); err != nil || got.N != 7 || got.K != "b|GHS|gym" {
		t.Fatal(got, err)
	}
	if _, err := s.Read(tok, now.Add(2*time.Hour)); err == nil {
		t.Error("an expired button must not work")
	}
	if _, err := NewSigner("other").Read(tok, now); err == nil {
		t.Error("a button from another finch must not work")
	}
	body, sig, _ := strings.Cut(tok, ".")
	if _, err := s.Read(body[:len(body)-2]+"xx."+sig, now); err == nil {
		t.Error("a changed button must not work")
	}
	if _, err := s.Read(s.Make(Ticket{N: 1, A: Cancel, X: now.Add(time.Hour).Unix()}), now); err == nil {
		t.Error("cancel needs a subscription")
	}
	if _, err := s.Read(s.Make(Ticket{N: 1, A: "delete", X: now.Add(time.Hour).Unix()}), now); err == nil {
		t.Error("only known actions")
	}
}

func TestButtonsOnNtfy(t *testing.T) {
	var header string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { header = r.Header.Get("Actions") }))
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Transport = rewriteTLS{srv, client.Transport}
	err := (&Sender{URL: "https://ntfy.sh/x", Client: client}).Send(context.Background(), "t", "b",
		Button{Label: "that's fine", URL: "https://finch.example/act/abc"}, Button{Label: "open inbox", URL: "https://finch.example/inbox", View: true})
	if err != nil || header != "http, that's fine, https://finch.example/act/abc, method=POST, clear=true; view, open inbox, https://finch.example/inbox" {
		t.Fatalf("%q %v", header, err)
	}
	if got := links([]Button{{Label: "that's fine", URL: "https://f.example/act/abc"}}); got != "\nthat's fine: https://f.example/act/abc" {
		t.Errorf("%q", got)
	}
}

func TestRelearnNotice(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var got []got
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, struct{ path, title, ctype, body string }{r.Header.Get("Actions"), r.Header.Get("Title"), "", string(b)})
	}))
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Transport = rewriteTLS{srv, client.Transport}
	w := &Watcher{Store: st, Send: &Sender{URL: "https://ntfy.sh/x", Client: client}, BaseURL: "https://finch.example", Signer: NewSigner("s")}
	r := &store.Relearn{ID: 3, Bank: "gh-bank", Decision: "relearn", Reason: "PRIVATE words about CORNER SHOP", Alerts: []int64{1, 2}, Draft: 9}
	w.Relearn(context.Background(), r)
	w.Relearn(context.Background(), r)
	if len(got) != 1 || got[0].title != "finch · the naturalist wants to re-learn gh-bank" || strings.Contains(got[0].body, "PRIVATE") ||
		!strings.Contains(got[0].body, "2 answers") || got[0].path != "view, check answers, https://finch.example/inbox#teach" {
		t.Fatalf("fixed words, told once, with a check answers button: %+v", got)
	}
}

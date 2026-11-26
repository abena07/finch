package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/store"
)

// echo treats each alert's text as the parser's output.
type echo struct {
	fail int
	runs int
}

func (e *echo) Run(_ context.Context, _ []byte, texts []string) ([]runner.Output, error) {
	if e.runs++; e.runs <= e.fail {
		return nil, errors.New("sprite is down")
	}
	if texts[0] == "crash" {
		return []runner.Output{{Failure: runner.Crash}}, nil
	}
	return []runner.Output{{Stdout: []byte(texts[0])}}, nil
}

type fixture struct {
	*Service
	echo *echo
	now  time.Time
	path string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{echo: &echo{}, now: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC), path: path}
	f.Service = New(st, f.echo, nil)
	f.Now = func() time.Time { return f.now }
	return f
}

func (f *fixture) learn(t *testing.T, bank string) {
	t.Helper()
	run, err := f.Store.StartRun(bank, "h", struct{}{}, "code")
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := f.Store.Creatures(run.ID)
	if err := f.Store.FinishRun(run.ID, "done", "target", cs[0].ID); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) send(t *testing.T, sender, text string) *store.Alert {
	t.Helper()
	a, _, err := f.Add(sender, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, _ = f.Store.Alert(a.ID)
	return a
}

func tx(dir string, amount, balance float64, account, date string) string {
	m := map[string]any{"is_transaction": true, "amount": amount, "currency": "GBP", "direction": dir, "account": account}
	if balance >= 0 {
		m["balance_after"] = balance
	}
	if date != "" {
		m["date"] = date
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestUnknownThenLearned(t *testing.T) {
	f := setup(t)
	text := tx("debit", 5, 10, "4827", "2026-11-01")
	if a := f.send(t, "MyBank", text); a.Status != store.Unknown || f.echo.runs != 0 {
		t.Fatalf("%+v", a)
	}
	if err := f.Store.SetSender(Normal(" mybank "), "b"); err != nil {
		t.Fatal(err)
	}
	_ = f.drain(context.Background())
	if a, _ := f.Store.Alert(1); a.Status != store.Unknown { // linked, but no parser yet
		t.Fatalf("%+v", a)
	}
	f.learn(t, "b")
	if err := f.Store.Requeue("b"); err != nil {
		t.Fatal(err)
	}
	_ = f.drain(context.Background())
	if a, _ := f.Store.Alert(1); a.Status != store.Parsed || a.Bank != "b" || a.Creature == 0 {
		t.Fatalf("%+v", a)
	}
}

func TestOutcomes(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	for text, want := range map[string]string{
		tx("debit", 5, 10, "", "2026-11-01"):             store.Parsed,
		`{"is_transaction":false}`:                       store.NotTransaction,
		`{"unknown":true}`:                               store.Unread,
		`crash`:                                          store.Unread,
		`not json`:                                       store.Unread,
		tx("sideways", 5, 10, "", "2026-11-01"):          store.Unread,
		tx("debit", -5, 10, "", "2026-11-01"):            store.Unread,
		tx("debit", 5, 10, "", "2026-13-45"):             store.Unread,
		tx("debit", 6, 10, strings.Repeat("9", 300), ""): store.Unread,
	} {
		if a := f.send(t, "bank", text); a.Status != want {
			t.Errorf("%.60s: %s, want %s", text, a.Status, want)
		}
	}
}

func TestMissingDateIsAssumed(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	a := f.send(t, "bank", tx("debit", 5, 10, "", ""))
	var got dataset.Transaction
	if err := json.Unmarshal(a.Parsed, &got); err != nil || !a.AssumedDate || *got.Date != "2026-11-25" {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestRepeats(t *testing.T) {
	f := setup(t)
	first, _, _ := f.Add("bank", "same")
	f.now = f.now.Add(time.Minute)
	if a, dup, _ := f.Add("BANK ", "same"); !dup || a.ID != first.ID {
		t.Errorf("quick repeat: %+v %t", a, dup)
	}
	f.now = f.now.Add(time.Hour) // could be a second real payment
	if a, dup, _ := f.Add("bank", "same"); dup || a.RepeatOf != first.ID {
		t.Errorf("later repeat: %+v %t", a, dup)
	}
}

func TestInfrastructureFailures(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	f.echo.fail = 2
	if a := f.send(t, "bank", tx("debit", 5, 10, "", "2026-11-01")); a.Status != store.Parsed || f.echo.runs != 3 {
		t.Errorf("%+v after %d runs", a, f.echo.runs)
	}
	f.echo.fail, f.echo.runs = 99, 0
	if a := f.send(t, "bank", "x"); a.Status != store.Unread || f.echo.runs != maxTries {
		t.Errorf("%+v after %d runs", a, f.echo.runs)
	}
}

func TestRestartFinishesWaitingAlerts(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	if _, _, err := f.Add("bank", tx("debit", 5, 10, "", "2026-11-01")); err != nil {
		t.Fatal(err)
	}
	f.Store.Close() // crash before reading it
	st, err := store.Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := New(st, &echo{}, nil)
	s.Now = f.Now
	go func() { s.Work(ctx); close(done) }()
	status := ""
	for range 200 {
		a, _ := st.Alert(1)
		if status = a.Status; status == store.Parsed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if status != store.Parsed {
		t.Error(status)
	}
}

func TestAccounts(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	for _, text := range []string{
		tx("debit", 10, 90, "4827", "2026-11-02"),
		tx("credit", 50, 250, "1930", "2026-11-02"), // savings at the same bank
		tx("debit", 20, 69, "4827", "2026-11-03"),   // 70 expected: a fee of 1
		tx("debit", 5, 100, "4827", "2026-11-01"),   // arrives late, must not win
		tx("debit", 7, -1, "0007", "2026-11-03"),    // never states a balance
	} {
		f.now = f.now.Add(time.Minute)
		if a := f.send(t, "bank", text); a.Status != store.Parsed {
			t.Fatalf("%s: %s", text, a.Status)
		}
	}
	got, err := f.Accounts()
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Account != "0007" || got[0].Balance != nil {
		t.Errorf("%+v", got[0])
	}
	if got[1].Account != "1930" || *got[1].Balance != 250 || len(got[1].Warnings) != 0 {
		t.Errorf("%+v", got[1])
	}
	if got[2].Account != "4827" || *got[2].Balance != 69 || got[2].AsOf != "2026-11-03" || len(got[2].Warnings) != 1 {
		t.Errorf("%+v", got[2])
	}
}

func TestTextsAreForgotten(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	f.send(t, "bank", tx("debit", 5, 10, "", "2026-11-01"))
	if err := f.Store.ForgetTexts(f.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if a, _ := f.Store.Alert(1); a.Text != "" || a.Parsed == nil || a.Status != store.Parsed {
		t.Errorf("%+v", a)
	}
}

func TestMoveAndDelete(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	a := f.send(t, "stranger", tx("debit", 5, 10, "", "2026-11-01"))
	if a.Status != store.Unknown {
		t.Fatalf("%+v", a)
	}
	if ok, err := f.Store.SetAlertBank(a.ID, "b"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// A result worked out before the move must not be saved.
	a.Status, a.Bank = store.Parsed, "old"
	if err := f.Store.FinishAlert(a); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Store.Alert(a.ID); got.Status != store.Pending {
		t.Fatalf("stale result saved: %+v", got)
	}
	_ = f.drain(context.Background())
	if got, _ := f.Store.Alert(a.ID); got.Status != store.Parsed || got.Bank != "b" {
		t.Fatalf("%+v", got)
	}
	if ok, _ := f.Store.DeleteAlert(a.ID); !ok {
		t.Error("not deleted")
	}
	if ok, _ := f.Store.DeleteAlert(a.ID); ok {
		t.Error("deleted twice")
	}
}

func TestSuggest(t *testing.T) {
	for text, want := range map[string]string{
		"You spent £25.40 at Made Up Books on 25 Nov 2026 with card ending 9041. Balance: £487.30":                 "uk-bank",
		"Acct: ******7781 Amt: NGN900.00 DR Desc: POS PURCHASE AT NEW PLACE Date: 01-DEC-2026 Avail Bal: NGN10.00": "ng-bank",
		"see you at lunch tomorrow?": "",
		"":                           "",
	} {
		// Only public samples, so the result does not depend on private files.
		if got, err := Suggest(publicOnly(t), text); err != nil || got != want {
			t.Errorf("%.40s: %q %v", text, got, err)
		}
	}
}

func publicOnly(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob("../../testdata/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSubscriptions(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	pay := func(name string, amount float64, date string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"is_transaction": true, "amount": amount, "currency": "GHS", "direction": "debit", "counterparty": name, "date": date})
		f.now = f.now.Add(time.Hour)
		if a := f.send(t, "bank", string(b)); a.Status != store.Parsed {
			t.Fatal(a.Status)
		}
	}
	pay("SPOTIFY P1A2", 46.23, "2026-08-30")
	pay("SPOTIFY P9Z8", 46.23, "2026-09-30")
	pay("Spotify", 46.23, "2026-10-30")
	pay("SPOTIFY X77", 52.10, "2026-11-29") // tax added
	pay("demo cloud", 60.0, "2026-08-09")
	pay("demo cloud", 61.5, "2026-09-09")
	pay("demo cloud", 64.0, "2026-10-09") // varies: foreign currency?
	pay("corner shop", 12, "2026-11-01")  // not monthly
	pay("corner shop", 9, "2026-11-03")
	pay("corner shop", 14, "2026-11-20")
	pay("gym", 100, "2026-07-15")
	pay("gym", 100, "2026-08-15")
	pay("gym", 100, "2026-10-15") // a missed month is still monthly
	f.now = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	subs, err := f.Subscriptions()
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Subscription{}
	for _, s := range subs {
		by[s.Name] = s
	}
	if len(subs) != 3 || by["SPOTIFY X77"].Charges != 4 {
		t.Fatalf("%+v", subs)
	}
	sp := by["SPOTIFY X77"]
	if sp.Usual != 46.23 || len(sp.Notes) != 1 || !strings.Contains(sp.Notes[0], "up by 5.87") || strings.Contains(sp.Notes[0], "exchange") {
		t.Errorf("%+v", sp)
	}
	if c := by["demo cloud"]; len(c.Notes) != 2 || !strings.Contains(c.Notes[0], "exchange rate") || !strings.Contains(c.Notes[1], "no charge has come") {
		t.Errorf("%+v", c)
	}
	if g := by["gym"]; g.EveryDays != 31 || g.NextDue != "2026-11-15" || len(g.Notes) != 1 { // 15 days late
		t.Errorf("%+v", g)
	}
	// Cancel spotify before its last charge: that charge is a surprise.
	if err := f.Store.SetCancelled(sp.Key, time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), true); err != nil {
		t.Fatal(err)
	}
	subs, _ = f.Subscriptions()
	for _, s := range subs {
		if s.Key == sp.Key && (s.Cancelled != "2026-11-10" || !strings.Contains(strings.Join(s.Notes, "|"), "after you marked it cancelled")) {
			t.Errorf("%+v", s)
		}
	}
}

func TestChargedTwice(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.Store.SetSender("bank", "b")
	pay := func(amount float64, date, ref string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"is_transaction": true, "amount": amount, "currency": "GHS", "direction": "debit", "counterparty": "STREAM " + ref, "date": date})
		f.now = f.now.Add(time.Hour) // later than the repeat window
		if a := f.send(t, "bank", string(b)); a.Status != store.Parsed {
			t.Fatal(a.Status)
		}
	}
	pay(15.99, "2026-08-30", "A1")
	pay(15.99, "2026-09-30", "B2")
	pay(15.99, "2026-10-30", "C3")
	pay(15.99, "2026-10-31", "D4") // charged twice
	pay(15.99, "2026-10-31", "D4") // the same text arriving again
	f.now = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	subs, err := f.Subscriptions()
	if err != nil || len(subs) != 1 {
		t.Fatalf("%+v %v", subs, err)
	}
	s := subs[0]
	notes := strings.Join(s.Notes, " | ")
	if s.Charges != 3 || s.EveryDays != 31 || s.NextDue != "2026-11-30" || strings.Count(notes, "charged twice") != 2 || strings.Count(notes, "same text sent twice") != 1 {
		t.Errorf("%+v", s)
	}
}

func TestBankChangeNoticed(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	f.learn(t, "never")
	if err := f.Store.SetSender("mybank", "b"); err != nil {
		t.Fatal(err)
	}
	if err := f.Store.SetSender("other", "never"); err != nil {
		t.Fatal(err)
	}
	changes := func() []Change {
		t.Helper()
		c, err := f.Changes()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	f.send(t, "MyBank", tx("debit", 5, 10, "4827", "2026-11-01"))
	f.send(t, "other", "new words 1")
	f.send(t, "other", "new words 2")
	if a := f.send(t, "MyBank", "new words 1"); a.Status != store.Unread {
		t.Fatalf("%+v", a)
	}
	if c := changes(); len(c) != 0 {
		t.Fatalf("one odd text is not a change, and a bank never read is not one: %+v", c)
	}
	f.now = f.now.Add(time.Hour)
	last := f.send(t, "MyBank", "new words 2")
	c := changes()
	if len(c) != 1 || c[0].Bank != "b" || c[0].Unread != 2 || len(c[0].Alerts) != 2 || c[0].Alerts[1] != last.ID || c[0].Since != "2026-11-25" {
		t.Fatalf("%+v", c)
	}
	f.send(t, "MyBank", tx("credit", 1, 11, "4827", "2026-11-02"))
	if c := changes(); len(c) != 0 {
		t.Fatalf("a good read after means it still reads them: %+v", c)
	}
}

func TestSkippedPaymentsCountAsAChange(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	if err := f.Store.SetSender("mybank", "b"); err != nil {
		t.Fatal(err)
	}
	f.send(t, "MyBank", tx("debit", 5, 10, "4827", "2026-11-01"))
	skip := func(text string) {
		t.Helper()
		// the echo parser reads this as not a payment, whatever the text says
		a, _, err := f.Add("MyBank", `{"is_transaction":false,"note":"`+text+`"}`)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.drain(context.Background()); err != nil {
			t.Fatal(err)
		}
		if a, _ = f.Store.Alert(a.ID); a.Status != store.NotTransaction {
			t.Fatalf("%+v", a)
		}
	}
	skip("your code is 123456")
	skip("save 10% this weekend")
	if c, _ := f.Changes(); len(c) != 0 {
		t.Fatalf("codes and promos are not payments: %+v", c)
	}
	skip("you paid 23.45 GBP to a shop")
	skip("£8.10 left your card")
	if c, _ := f.Changes(); len(c) != 1 || c[0].Unread != 2 {
		t.Fatalf("%+v", c)
	}
}

func TestMonthlyReport(t *testing.T) {
	f := setup(t)
	f.learn(t, "b")
	if err := f.Store.SetSender("mybank", "b"); err != nil {
		t.Fatal(err)
	}
	pay := func(dir string, amount float64, who, date string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"is_transaction": true, "amount": amount, "currency": "GHS", "direction": dir, "counterparty": who, "date": date, "account": "1234"})
		f.send(t, "MyBank", string(b))
	}
	pay("debit", 100, "SHOP", "2026-10-02")
	pay("debit", 30, "SHOP", "2026-11-02")
	pay("debit", 20, " shop ", "2026-11-05")
	pay("debit", 70, "GYM", "2026-11-09")
	pay("credit", 500, "WORK", "2026-11-25")
	months, err := f.Months()
	if err != nil || len(months) != 2 || months[0] != "2026-11" {
		t.Fatal(months, err)
	}
	rs, err := f.Reports("2026-11")
	if err != nil || len(rs) != 1 {
		t.Fatal(rs, err)
	}
	r := rs[0]
	if r.In != 500 || r.Out != 120 || r.Payments != 3 || r.PrevOut != 100 || r.Change == nil || *r.Change != 20 {
		t.Fatalf("%+v", r)
	}
	if len(r.Top) != 2 || r.Top[0].Name != "GYM" || r.Top[1].Amount != 50 || r.Top[1].Count != 2 {
		t.Fatalf("names that differ only in case and spaces are one place: %+v", r.Top)
	}
	if r.Biggest == nil || r.Biggest.Name != "GYM" || r.Biggest.Date != "2026-11-09" {
		t.Fatalf("%+v", r.Biggest)
	}
	if rs, _ := f.Reports("2026-09"); len(rs) != 0 {
		t.Fatalf("an empty month has no report: %+v", rs)
	}
}

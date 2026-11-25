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

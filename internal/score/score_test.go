package score

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/runner"
)

func p[T any](v T) *T { return &v }

var tx = dataset.Sample{Text: "t", Expected: dataset.Transaction{
	IsTransaction: true, Amount: p(10.5), Currency: p("USD"), Direction: p("debit"),
	Counterparty: p("Demo Shop"), Date: p("2026-10-01"),
}}
var promo = dataset.Sample{Text: "p", Holdout: true}

func TestScoreSample(t *testing.T) {
	const right = `{"is_transaction":true,"amount":10.50,"currency":"USD","direction":"debit","counterparty":" demo  SHOP ","date":"2026-10-01","balance_after":null}`
	for _, c := range []struct {
		name, out string
		s         dataset.Sample
		want      float64
		fail      runner.Failure
	}{
		{"perfect, spacing and case ignored", right, tx, 1, ""},
		{"missing nullable key counts as null", `{"is_transaction":true,"amount":10.5,"currency":"USD","direction":"debit","counterparty":"demo shop","date":"2026-10-01"}`, tx, 1, ""},
		{"one wrong", `{"is_transaction":true,"amount":11,"currency":"USD","direction":"debit","counterparty":"demo shop","date":"2026-10-01"}`, tx, 7.0 / 8, ""},
		{"invented account", `{"is_transaction":true,"amount":10.5,"currency":"USD","direction":"debit","counterparty":"demo shop","date":"2026-10-01","account":"1234"}`, tx, 7.0 / 8, ""},
		{"invented balance", `{"is_transaction":true,"amount":10.5,"currency":"USD","direction":"debit","counterparty":"demo shop","date":"2026-10-01","balance_after":1}`, tx, 7.0 / 8, ""},
		{"wrong is_transaction scores nothing", `{"is_transaction":false}`, tx, 0, ""},
		{"promo", `{"is_transaction":false}`, promo, 1, ""},
		{"promo called a transaction", right, promo, 0, ""},
		{"not json", `hello`, tx, 0, BadOutput},
		{"empty", ``, tx, 0, BadOutput},
		{"null", `null`, tx, 0, BadOutput},
		{"two objects", right + right, tx, 0, BadOutput},
		{"says unknown", `{"unknown":true}`, tx, 0, Unknown},
		{"NaN", `{"is_transaction":true,"amount":NaN}`, tx, 0, BadOutput},
		{"string amount", `{"is_transaction":true,"amount":"10.5"}`, tx, 0, BadOutput},
		{"no is_transaction", `{"amount":10.5}`, promo, 0, BadOutput},
	} {
		r := scoreSample(c.s, runner.Output{Stdout: []byte(c.out)})
		if math.Abs(r.Score-c.want) > 1e-9 || r.Failure != c.fail {
			t.Errorf("%s: score %v failure %q", c.name, r.Score, r.Failure)
		}
	}
	if r := scoreSample(promo, runner.Output{Stdout: []byte(`{"is_transaction":false}`), Failure: runner.Timeout}); r.Score != 0 || r.Failure != runner.Timeout {
		t.Errorf("timeout must score 0: %+v", r)
	}
}

type fake struct {
	outs []runner.Output
	err  error
}

func (f fake) Run(context.Context, []byte, []string) ([]runner.Output, error) { return f.outs, f.err }

func TestEvaluateSplits(t *testing.T) {
	bank := &dataset.Bank{Name: "b", Samples: []dataset.Sample{tx, promo}}
	rep, err := Evaluate(context.Background(), fake{outs: []runner.Output{
		{Failure: runner.Crash}, {Stdout: []byte(`{"is_transaction":false}`)},
	}}, nil, bank)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Train.Accuracy != 0 || rep.Train.Failures[runner.Crash] != 1 || rep.Holdout.Accuracy != 1 {
		t.Fatalf("%+v", rep)
	}
	if _, ok := rep.Holdout.Fields["amount"]; ok {
		t.Error("amount must not be scored on non-transactions")
	}
	if _, err := Evaluate(context.Background(), fake{err: errors.New("down")}, nil, bank); err == nil {
		t.Error("runner error must not become a score")
	}
	if _, err := Evaluate(context.Background(), fake{}, nil, bank); err == nil {
		t.Error("short output must be an error")
	}
}

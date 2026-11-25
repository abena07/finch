// Package score turns parser output into fitness.
package score

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/runner"
)

var Fields = []string{"is_transaction", "amount", "currency", "direction", "counterparty", "date", "balance_after", "account"}

// Unknown marks a parser that said it does not recognise the alert. It scores 0,
// but is worth telling apart from a wrong answer.
const Unknown runner.Failure = "unknown"

// BadOutput marks a run that exited cleanly but printed invalid JSON.
const BadOutput runner.Failure = "bad_output"

type SampleResult struct {
	Sample  dataset.Sample
	Score   float64 // 0..1
	Wrong   []string
	Failure runner.Failure
	Got     *dataset.Transaction
}

type Split struct {
	Samples  int
	Accuracy float64            // mean sample score
	Fields   map[string]float64 // accuracy per field, over transactions (is_transaction: all samples)
	Failures map[runner.Failure]int
}

type Report struct {
	Bank    string
	Train   Split // drives selection and mutation
	Holdout Split // never shown to the LLM
	Results []SampleResult
}

// Evaluate runs a parser over every sample of a bank.
func Evaluate(ctx context.Context, r runner.Runner, parser []byte, bank *dataset.Bank) (*Report, error) {
	texts := make([]string, len(bank.Samples))
	for i, s := range bank.Samples {
		texts[i] = s.Text
	}
	outs, err := r.Run(ctx, parser, texts)
	if err != nil {
		return nil, err
	}
	if len(outs) != len(texts) {
		return nil, fmt.Errorf("runner returned %d outputs for %d texts", len(outs), len(texts))
	}
	rep := &Report{Bank: bank.Name}
	var train, holdout []SampleResult
	for i, s := range bank.Samples {
		res := scoreSample(s, outs[i])
		rep.Results = append(rep.Results, res)
		if s.Holdout {
			holdout = append(holdout, res)
		} else {
			train = append(train, res)
		}
	}
	rep.Train, rep.Holdout = summarize(train), summarize(holdout)
	return rep, nil
}

func scoreSample(s dataset.Sample, out runner.Output) SampleResult {
	res := SampleResult{Sample: s, Failure: out.Failure}
	if res.Failure == runner.OK {
		got, err := parse(out.Stdout)
		if errors.Is(err, errUnknown) {
			res.Failure = Unknown
		} else if err != nil {
			res.Failure = BadOutput
		} else {
			res.Got = got
		}
	}
	fields := Fields
	if !s.Expected.IsTransaction {
		fields = Fields[:1]
	}
	// Getting is_transaction wrong scores 0 for the whole sample. Otherwise
	// printing nulls would earn points for fields that are meant to be null.
	if res.Got == nil || res.Got.IsTransaction != s.Expected.IsTransaction {
		res.Wrong = fields
		return res
	}
	for _, f := range fields {
		if !match(f, res.Got, &s.Expected) {
			res.Wrong = append(res.Wrong, f)
		}
	}
	res.Score = 1 - float64(len(res.Wrong))/float64(len(fields))
	return res
}

var errUnknown = errors.New("parser does not recognise the alert")

// parse accepts exactly one JSON object with correctly typed fields.
func parse(stdout []byte) (*dataset.Transaction, error) {
	dec := json.NewDecoder(bytes.NewReader(stdout))
	var raw struct {
		Unknown       bool  `json:"unknown"`
		IsTransaction *bool `json:"is_transaction"`
		dataset.Transaction
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing output")
	}
	if raw.Unknown {
		return nil, errUnknown
	}
	if raw.IsTransaction == nil {
		return nil, errors.New("missing is_transaction")
	}
	t := raw.Transaction
	t.IsTransaction = *raw.IsTransaction
	return &t, nil
}

func match(field string, got, want *dataset.Transaction) bool {
	switch field {
	case "is_transaction":
		return got.IsTransaction == want.IsTransaction
	case "amount":
		return sameMoney(got.Amount, want.Amount)
	case "currency":
		return sameText(got.Currency, want.Currency)
	case "direction":
		return sameText(got.Direction, want.Direction)
	case "counterparty":
		return sameText(got.Counterparty, want.Counterparty)
	case "date":
		return sameText(got.Date, want.Date)
	case "account":
		return sameText(got.Account, want.Account)
	case "balance_after":
		return sameMoney(got.BalanceAfter, want.BalanceAfter)
	}
	panic("unknown field " + field)
}

func sameMoney(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return math.Abs(*a-*b) < 0.005
}

// sameText ignores case and spacing.
func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return strings.EqualFold(strings.Join(strings.Fields(*a), " "), strings.Join(strings.Fields(*b), " "))
}

func summarize(rs []SampleResult) Split {
	sp := Split{Samples: len(rs), Fields: map[string]float64{}, Failures: map[runner.Failure]int{}}
	if len(rs) == 0 {
		return sp
	}
	right, total := map[string]int{}, map[string]int{}
	for _, r := range rs {
		sp.Accuracy += r.Score
		if r.Failure != runner.OK {
			sp.Failures[r.Failure]++
		}
		wrong := map[string]bool{}
		for _, f := range r.Wrong {
			wrong[f] = true
		}
		for i, f := range Fields {
			if i > 0 && !r.Sample.Expected.IsTransaction {
				break
			}
			total[f]++
			if !wrong[f] {
				right[f]++
			}
		}
	}
	sp.Accuracy /= float64(len(rs))
	for f, n := range total {
		sp.Fields[f] = float64(right[f]) / float64(n)
	}
	return sp
}

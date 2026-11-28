// Package alerts reads incoming alerts with evolved parsers. No LLM is involved.
package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/score"
	"github.com/abena07/finch/internal/store"
)

const (
	maxTries = 3
	Keep     = 30 * 24 * time.Hour // how long original texts are kept
)

type Service struct {
	Store  *store.Store
	Runner runner.Runner
	Hold   func(context.Context) (release func(), err error) // keeps the Sprite awake
	Now    func() time.Time
	OnAdd  func(a *store.Alert) // told about each new alert, such as to check its links
	OnRead func()               // told after a batch of alerts has been read

	wake chan struct{}
}

func New(st *store.Store, r runner.Runner, hold func(context.Context) (func(), error)) *Service {
	return &Service{Store: st, Runner: r, Hold: hold, Now: time.Now, wake: make(chan struct{}, 1)}
}

// Normal makes the same sender compare equal.
func Normal(sender string) string { return strings.ToLower(strings.Join(strings.Fields(sender), " ")) }

// Add stores an alert and queues it.
func (s *Service) Add(sender, text string) (*store.Alert, bool, error) {
	a, dup, err := s.Store.AddAlert(Normal(sender), strings.TrimSpace(text), s.Now())
	if err == nil && !dup {
		s.Wake()
		if s.OnAdd != nil {
			s.OnAdd(a)
		}
	}
	return a, dup, err
}

// Wake tells the worker there may be something to read.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Work reads queued alerts until ctx ends. Alerts left by a crash are picked up
// at the start.
func (s *Service) Work(ctx context.Context) {
	s.Wake()
	clean := time.NewTicker(6 * time.Hour)
	defer clean.Stop()
	for {
		if err := s.Store.ForgetTexts(s.Now().Add(-Keep)); err != nil {
			log.Print("alerts: ", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-clean.C:
			continue
		case <-s.wake:
		}
		if err := s.drain(ctx); err != nil && ctx.Err() == nil {
			log.Print("alerts: ", err)
		}
	}
}

func (s *Service) drain(ctx context.Context) error {
	list, err := s.Store.Alerts(store.Pending, 100)
	if err != nil || len(list) == 0 {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if s.Hold != nil {
		release, err := s.Hold(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	if r, ok := s.Runner.(interface{ Reset(context.Context) error }); ok {
		// Clean up now, while awake, so the next alert is read sooner.
		defer func() {
			if err := r.Reset(ctx); err != nil {
				log.Print("alerts: reset: ", err)
			}
		}()
	}
	for len(list) > 0 {
		for _, a := range list {
			if err := s.read(ctx, a); err != nil {
				return err
			}
		}
		if list, err = s.Store.Alerts(store.Pending, 100); err != nil {
			return err
		}
	}
	if s.OnRead != nil {
		go s.OnRead()
	}
	return nil
}

func (s *Service) read(ctx context.Context, a *store.Alert) error {
	bank := a.Chosen
	if bank == "" {
		var err error
		if bank, err = s.Store.SenderBank(a.Sender); err != nil {
			return err
		}
	}
	a.Bank = bank
	var err error
	var p *store.Creature
	if bank != "" {
		if p, err = s.Store.Parser(bank); err != nil {
			return err
		}
	}
	if p == nil {
		a.Status = store.Unknown
		return s.Store.FinishAlert(a)
	}
	a.Creature = p.ID
	for {
		tries, err := s.Store.CountTry(a.ID)
		if err != nil {
			return err
		}
		if tries > maxTries {
			a.Status = store.Unread
			return s.Store.FinishAlert(a)
		}
		outs, err := s.Runner.Run(ctx, []byte(p.Code), []string{a.Text})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && len(outs) == 1 {
			return s.finish(a, outs[0])
		}
		log.Printf("alert %d: try %d: %v", a.ID, tries, err)
	}
}

func (s *Service) finish(a *store.Alert, out runner.Output) error {
	a.Status = store.Unread
	if out.Failure == runner.OK {
		if t, err := score.Parse(out.Stdout); err == nil && sane(t) {
			switch {
			case !t.IsTransaction:
				a.Status = store.NotTransaction
			default:
				a.Status = store.Parsed
				if t.Date == nil {
					d := time.UnixMilli(a.Received).UTC().Format(time.DateOnly)
					t.Date, a.AssumedDate = &d, true
				}
				if a.Parsed, err = json.Marshal(t); err != nil {
					return err
				}
			}
		}
	}
	return s.Store.FinishAlert(a)
}

// sane checks what a parser claims, because its code is untrusted.
func sane(t *dataset.Transaction) bool {
	if !t.IsTransaction {
		return true
	}
	for _, s := range []*string{t.Currency, t.Direction, t.Counterparty, t.Date, t.Account} {
		if s != nil && len(*s) > 200 {
			return false
		}
	}
	if t.Amount == nil || *t.Amount <= 0 || *t.Amount > 1e12 || t.Currency == nil || len(*t.Currency) != 3 ||
		t.Direction == nil || *t.Direction != "debit" && *t.Direction != "credit" {
		return false
	}
	if t.Date != nil {
		if _, err := time.Parse(time.DateOnly, *t.Date); err != nil {
			return false
		}
	}
	return t.BalanceAfter == nil || math.Abs(*t.BalanceAfter) < 1e12
}

// Account is the latest known state of one account.
type Account struct {
	Bank     string   `json:"bank"`
	Account  string   `json:"account"` // "" when alerts do not say
	Currency string   `json:"currency"`
	Balance  *float64 `json:"balance"` // null when no alert has stated one
	AsOf     string   `json:"as_of,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Accounts builds balances from the alerts. A balance is what the bank last said,
// never a sum, so one missed alert does not throw off later ones.
func (s *Service) Accounts() ([]Account, error) {
	list, err := s.Store.Alerts(store.Parsed, 100_000)
	if err != nil {
		return nil, err
	}
	type entry struct {
		id int64
		t  dataset.Transaction
	}
	type key struct{ bank, account, currency string }
	groups := map[key][]entry{}
	for _, a := range list {
		var t dataset.Transaction
		if err := json.Unmarshal(a.Parsed, &t); err != nil {
			return nil, fmt.Errorf("alert %d: %w", a.ID, err)
		}
		k := key{bank: a.Bank, currency: strings.ToUpper(*t.Currency)}
		if t.Account != nil {
			k.account = *t.Account
		}
		groups[k] = append(groups[k], entry{a.ID, t})
	}
	out := []Account{}
	for k, es := range groups {
		// Older alerts that arrive late must not replace a newer balance.
		sort.SliceStable(es, func(i, j int) bool { return *es[i].t.Date < *es[j].t.Date })
		acc := Account{Bank: k.bank, Account: k.account, Currency: k.currency}
		var prev *float64
		for _, e := range es {
			if e.t.BalanceAfter == nil {
				if prev != nil { // the next stated balance cannot be checked exactly
					prev = add(*prev, e.t)
				}
				continue
			}
			if prev != nil {
				want := *add(*prev, e.t)
				if diff := *e.t.BalanceAfter - want; math.Abs(diff) >= 0.005 {
					acc.Warnings = append(acc.Warnings, fmt.Sprintf("alert %d: balance is %.2f, expected %.2f. a fee, or a missed or misread alert", e.id, *e.t.BalanceAfter, want))
				}
			}
			acc.Balance, acc.AsOf, prev = e.t.BalanceAfter, *e.t.Date, e.t.BalanceAfter
		}
		if n := len(acc.Warnings); n > 10 {
			acc.Warnings = acc.Warnings[n-10:]
		}
		out = append(out, acc)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.Bank+"\x00"+a.Account+"\x00"+a.Currency < b.Bank+"\x00"+b.Account+"\x00"+b.Currency
	})
	return out, nil
}

func add(balance float64, t dataset.Transaction) *float64 {
	if *t.Direction == "credit" {
		balance += *t.Amount
	} else {
		balance -= *t.Amount
	}
	return &balance
}

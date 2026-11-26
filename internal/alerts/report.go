package alerts

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/store"
)

// Spot is where money went: one counterparty, or one payment.
type Spot struct {
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
	Count  int     `json:"count,omitempty"`
	Date   string  `json:"date,omitempty"`
}

// Report sums one month of transactions in one currency, across every account.
// It is plain arithmetic on what the parsers read. No llm is involved.
type Report struct {
	Month         string   `json:"month"` // YYYY-MM
	Currency      string   `json:"currency"`
	In            float64  `json:"in"`
	Out           float64  `json:"out"`
	Payments      int      `json:"payments"`
	Top           []Spot   `json:"top"`                              // where most money went, at most 5
	Biggest       *Spot    `json:"biggest,omitempty"`                // the largest single payment out
	Subscriptions float64  `json:"subscriptions_usual_monthly_cost"` // what active subscriptions usually cost a month, not what was paid
	PrevMonth     string   `json:"prev_month"`                       //
	PrevOut       float64  `json:"prev_out"`                         //
	Change        *float64 `json:"change,omitempty"`                 // percent change in money out since last month
	Accounts      []string `json:"accounts"`                         // bank · account, for the reader
	Notes         []string `json:"notes,omitempty"`                  // from subscriptions, for this month
}

type monthTx struct {
	bank string
	t    dataset.Transaction
}

// Months lists the months that have transactions, newest first.
func (s *Service) Months() ([]string, error) {
	txs, err := s.monthly()
	if err != nil {
		return nil, err
	}
	out := []string{}
	for m := range txs {
		out = append(out, m)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

func (s *Service) monthly() (map[string][]monthTx, error) {
	list, err := s.Store.Alerts(store.Parsed, 100_000)
	if err != nil {
		return nil, err
	}
	by := map[string][]monthTx{}
	for _, a := range list {
		var t dataset.Transaction
		if err := json.Unmarshal(a.Parsed, &t); err != nil {
			return nil, fmt.Errorf("alert %d: %w", a.ID, err)
		}
		if t.Date == nil || len(*t.Date) < 7 || t.Amount == nil || t.Currency == nil || t.Direction == nil {
			continue
		}
		by[(*t.Date)[:7]] = append(by[(*t.Date)[:7]], monthTx{a.Bank, t})
	}
	return by, nil
}

// prevMonth returns the month before a YYYY-MM month.
func prevMonth(m string) string {
	var y, mo int
	if _, err := fmt.Sscanf(m, "%d-%d", &y, &mo); err != nil {
		return ""
	}
	if mo--; mo == 0 {
		y, mo = y-1, 12
	}
	return fmt.Sprintf("%04d-%02d", y, mo)
}

// Reports sums a month, one report per currency.
func (s *Service) Reports(month string) ([]Report, error) {
	by, err := s.monthly()
	if err != nil {
		return nil, err
	}
	subs, err := s.Subscriptions()
	if err != nil {
		return nil, err
	}
	prev := prevMonth(month)
	reports := map[string]*Report{}
	get := func(cur string) *Report {
		if reports[cur] == nil {
			reports[cur] = &Report{Month: month, Currency: cur, PrevMonth: prev, Top: []Spot{}, Accounts: []string{}}
		}
		return reports[cur]
	}
	places := map[string]map[string]*Spot{}
	accounts := map[string]map[string]bool{}
	for _, x := range by[month] {
		cur := strings.ToUpper(*x.t.Currency)
		r := get(cur)
		if accounts[cur] == nil {
			accounts[cur], places[cur] = map[string]bool{}, map[string]*Spot{}
		}
		acc := x.bank
		if x.t.Account != nil && *x.t.Account != "" {
			acc += " · " + *x.t.Account
		}
		accounts[cur][acc] = true
		if *x.t.Direction == "credit" {
			r.In += *x.t.Amount
			continue
		}
		r.Out += *x.t.Amount
		r.Payments++
		name := "not stated"
		if x.t.Counterparty != nil && strings.TrimSpace(*x.t.Counterparty) != "" {
			name = strings.Join(strings.Fields(*x.t.Counterparty), " ")
		}
		key := nameKey(name)
		if places[cur][key] == nil {
			places[cur][key] = &Spot{Name: name}
		}
		places[cur][key].Amount += *x.t.Amount
		places[cur][key].Count++
		if r.Biggest == nil || *x.t.Amount > r.Biggest.Amount {
			r.Biggest = &Spot{Name: name, Amount: *x.t.Amount, Date: *x.t.Date}
		}
	}
	for _, x := range by[prev] {
		if cur := strings.ToUpper(*x.t.Currency); reports[cur] != nil && *x.t.Direction != "credit" {
			reports[cur].PrevOut += *x.t.Amount
		}
	}
	out := []Report{}
	for cur, r := range reports {
		for _, p := range places[cur] {
			r.Top = append(r.Top, *p)
		}
		sort.Slice(r.Top, func(i, j int) bool {
			if r.Top[i].Amount != r.Top[j].Amount {
				return r.Top[i].Amount > r.Top[j].Amount
			}
			return r.Top[i].Name < r.Top[j].Name
		})
		if len(r.Top) > 5 {
			r.Top = r.Top[:5]
		}
		for a := range accounts[cur] {
			r.Accounts = append(r.Accounts, a)
		}
		sort.Strings(r.Accounts)
		if r.PrevOut > 0 {
			c := math.Round((r.Out-r.PrevOut)/r.PrevOut*1000) / 10
			r.Change = &c
		}
		for _, sub := range subs {
			if sub.Currency != cur {
				continue
			}
			if sub.Cancelled == "" && sub.EveryDays > 0 {
				r.Subscriptions += sub.Usual * 30 / float64(sub.EveryDays)
			}
			for _, n := range sub.Notes {
				if strings.Contains(n, month) {
					r.Notes = append(r.Notes, sub.Name+": "+n)
				}
			}
		}
		r.In, r.Out, r.PrevOut = cents(r.In), cents(r.Out), cents(r.PrevOut)
		r.Subscriptions = cents(r.Subscriptions)
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out, nil
}

func cents(x float64) float64 { return math.Round(x*100) / 100 }

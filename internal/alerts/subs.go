package alerts

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/store"
)

// Subscription is a payment that repeats about monthly, found from the alerts.
type Subscription struct {
	Key       string   `json:"key"`
	Bank      string   `json:"bank"`
	Name      string   `json:"name"`
	Currency  string   `json:"currency"`
	Usual     float64  `json:"usual"` // typical amount before the latest charge
	Last      float64  `json:"last"`
	LastDate  string   `json:"last_date"`
	Charges   int      `json:"charges"`
	EveryDays int      `json:"every_days"`
	NextDue   string   `json:"next_due"`
	Cancelled string   `json:"cancelled,omitempty"`
	Notes     []string `json:"notes,omitempty"`
	Events    []Event  `json:"events,omitempty"` // the notes worth telling the owner about at once
}

// Event kinds that finch tells the owner about at once.
const (
	PriceUp      = "price_up"
	ChargedTwice = "charged_twice"
	AfterCancel  = "after_cancel"
)

// Event is one change worth a phone notification.
type Event struct {
	Kind   string  `json:"kind"`
	Amount float64 `json:"amount"`
	Date   string  `json:"date"` // of the charge that caused it
	Note   string  `json:"note"`
}

type charge struct {
	date   time.Time
	amount float64
	name   string
	repeat bool // same text as an earlier alert
}

var noise = regexp.MustCompile(`\S*\d\S*|[^\p{L}\s&]`)

// nameKey groups charges whose names differ only by references or numbers.
func nameKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(noise.ReplaceAllString(s, " "))), " ")
}

// Subscriptions finds repeating charges and what changed about them. It needs
// at least three charges about a month apart, so a one-off is never included.
func (s *Service) Subscriptions() ([]Subscription, error) {
	list, err := s.Store.Alerts(store.Parsed, 100_000)
	if err != nil {
		return nil, err
	}
	cancelled, err := s.Store.Cancelled()
	if err != nil {
		return nil, err
	}
	groups := map[string][]charge{}
	for _, a := range list {
		var t dataset.Transaction
		if err := json.Unmarshal(a.Parsed, &t); err != nil {
			return nil, fmt.Errorf("alert %d: %w", a.ID, err)
		}
		if *t.Direction != "debit" || t.Counterparty == nil || t.Date == nil {
			continue
		}
		name := nameKey(*t.Counterparty)
		date, err := time.Parse(time.DateOnly, *t.Date)
		if name == "" || err != nil {
			continue
		}
		key := a.Bank + "|" + strings.ToUpper(*t.Currency) + "|" + name
		groups[key] = append(groups[key], charge{date, *t.Amount, strings.Join(strings.Fields(*t.Counterparty), " "), a.RepeatOf != 0})
	}
	today := s.Now().UTC().Truncate(24 * time.Hour)
	out := []Subscription{}
	for key, cs := range groups {
		sort.SliceStable(cs, func(i, j int) bool { return cs[i].date.Before(cs[j].date) })
		// A second charge of about the same amount within days of the one
		// before is a possible double charge, not part of the rhythm.
		var doubles []charge
		kept := cs[:1:1]
		for _, c := range cs[1:] {
			prev := kept[len(kept)-1]
			if c.date.Sub(prev.date).Hours()/24 <= 10 && math.Abs(c.amount-prev.amount) <= 0.1*prev.amount {
				doubles = append(doubles, c)
				continue
			}
			kept = append(kept, c)
		}
		cs = kept
		gaps := []float64{}
		for i := 1; i < len(cs); i++ {
			gaps = append(gaps, cs[i].date.Sub(cs[i-1].date).Hours()/24)
		}
		if len(cs) < 3 || !monthly(gaps) {
			continue
		}
		parts := strings.SplitN(key, "|", 3)
		last := cs[len(cs)-1]
		months := []float64{} // a skipped month counts as two
		for _, g := range gaps {
			if g > 45 {
				g /= 2
			}
			months = append(months, g)
		}
		every := int(math.Round(median(months)))
		sub := Subscription{Key: key, Bank: parts[0], Currency: parts[1], Name: last.name, Last: last.amount, LastDate: last.date.Format(time.DateOnly),
			Charges: len(cs), EveryDays: every, NextDue: last.date.AddDate(0, 0, every).Format(time.DateOnly)}
		before := []float64{}
		for _, c := range cs[max(0, len(cs)-4) : len(cs)-1] {
			before = append(before, c.amount)
		}
		sub.Usual = median(before)
		if diff := last.amount - sub.Usual; math.Abs(diff) >= 0.01 && math.Abs(diff) >= 0.03*sub.Usual {
			word := "up"
			if diff < 0 {
				word = "down"
			}
			note := fmt.Sprintf("price went %s by %.2f %s on %s, from about %.2f", word, math.Abs(diff), sub.Currency, sub.LastDate, sub.Usual)
			if spread(before) > 0.02 {
				note += ". earlier charges also varied, so it may be an exchange rate"
			}
			sub.Notes = append(sub.Notes, note)
			if diff > 0 {
				sub.Events = append(sub.Events, Event{PriceUp, last.amount, sub.LastDate, note})
			}
		}
		for _, d := range doubles {
			note := fmt.Sprintf("looks like you were charged twice: %.2f %s again on %s, though it is usually once every %d days", d.amount, sub.Currency, d.date.Format(time.DateOnly), every)
			if d.repeat {
				note += ". the text was the same as an earlier one, so it may just be the same text sent twice"
			}
			sub.Notes = append(sub.Notes, note)
			sub.Events = append(sub.Events, Event{ChargedTwice, d.amount, d.date.Format(time.DateOnly), note})
		}
		if when, ok := cancelled[key]; ok {
			sub.Cancelled = when.UTC().Format(time.DateOnly)
			for _, c := range cs {
				if !c.date.Before(when.UTC().Truncate(24 * time.Hour)) {
					note := fmt.Sprintf("charged %.2f %s on %s, after you marked it cancelled", c.amount, sub.Currency, c.date.Format(time.DateOnly))
					sub.Notes = append(sub.Notes, note)
					sub.Events = append(sub.Events, Event{AfterCancel, c.amount, c.date.Format(time.DateOnly), note})
				}
			}
		} else if late := today.Sub(last.date.AddDate(0, 0, every)).Hours() / 24; late > 7 {
			sub.Notes = append(sub.Notes, fmt.Sprintf("expected around %s, but no charge has come for %.0f days after that. it may have stopped, or the text may have been missed", sub.NextDue, late))
		}
		out = append(out, sub)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].NextDue < out[j].NextDue || out[i].NextDue == out[j].NextDue && out[i].Key < out[j].Key
	})
	return out, nil
}

// monthly allows one missed month among otherwise monthly gaps.
func monthly(gaps []float64) bool {
	missed := 0
	for _, g := range gaps {
		switch {
		case g >= 25 && g <= 35:
		case g >= 54 && g <= 66 && missed == 0:
			missed++
		default:
			return false
		}
	}
	return missed < len(gaps)
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}

// spread is the range of xs relative to their median.
func spread(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs {
		lo, hi = min(lo, x), max(hi, x)
	}
	return (hi - lo) / median(xs)
}

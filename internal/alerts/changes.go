package alerts

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/store"
)

// Streak is how many unread texts in a row, after good reads, suggest the bank
// changed how it writes. One can be a typo or an odd message; two in a row rarely are.
const Streak = 2

// Change is a bank whose parser used to read its texts and now cannot.
type Change struct {
	Bank   string  `json:"bank"`
	Unread int     `json:"unread"` // texts in a row it could not read, or skipped though they look like payments
	Since  string  `json:"since"`  // when the first of them arrived
	Alerts []int64 `json:"alerts"` // those that still have their text, to learn from
}

// money is an amount with cents, as payments are written. Codes and dates rarely are.
var money = regexp.MustCompile(`\d[\d,]*[.,]\d\d\b`)

// marks are how a currency may appear in a text, besides its code.
var marks = map[string][]string{"USD": {"$"}, "GBP": {"£"}, "EUR": {"€"}, "GHS": {"₵", "gh¢"}, "KES": {"ksh"}, "NGN": {"₦"}, "RWF": {"frw"}}

// missed reports whether a text the parser skipped as not a payment looks like
// one: an amount in a currency this bank's payments use.
func missed(a *store.Alert, currencies map[string]bool) bool {
	text := strings.ToLower(a.Text)
	if !money.MatchString(text) {
		return false
	}
	for c := range currencies {
		if strings.Contains(text, strings.ToLower(c)) {
			return true
		}
		for _, m := range marks[c] {
			if strings.Contains(text, m) {
				return true
			}
		}
	}
	return false
}

// Changes finds banks whose newest texts the parser cannot read, although it read
// earlier ones. A text it skipped as not a payment counts too when it looks like
// one. It only looks at what was already read, so it costs nothing.
func (s *Service) Changes() ([]Change, error) {
	var all []*store.Alert
	for _, st := range []string{store.Parsed, store.NotTransaction, store.Unread} {
		list, err := s.Store.Alerts(st, 100_000)
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Received != all[j].Received {
			return all[i].Received < all[j].Received
		}
		return all[i].ID < all[j].ID
	})
	byBank, currencies := map[string][]*store.Alert{}, map[string]map[string]bool{}
	for _, a := range all {
		if a.Bank == "" {
			continue
		}
		byBank[a.Bank] = append(byBank[a.Bank], a)
		var t dataset.Transaction
		if a.Status == store.Parsed && json.Unmarshal(a.Parsed, &t) == nil && t.Currency != nil {
			if currencies[a.Bank] == nil {
				currencies[a.Bank] = map[string]bool{}
			}
			currencies[a.Bank][strings.ToUpper(*t.Currency)] = true
		}
	}
	out := []Change{}
	for bank, list := range byBank {
		bad := func(a *store.Alert) bool {
			return a.Status == store.Unread || a.Status == store.NotTransaction && missed(a, currencies[bank])
		}
		end := len(list)
		for end > 0 && bad(list[end-1]) {
			end--
		}
		if len(list)-end < Streak || len(currencies[bank]) == 0 { // too few, or it never read a payment
			continue
		}
		c := Change{Bank: bank, Unread: len(list) - end, Alerts: []int64{}}
		c.Since = time.UnixMilli(list[end].Received).UTC().Format(time.DateOnly)
		for _, a := range list[end:] {
			if a.Text != "" {
				c.Alerts = append(c.Alerts, a.ID)
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bank < out[j].Bank })
	return out, nil
}

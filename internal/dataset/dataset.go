// Package dataset loads labelled alert samples.
package dataset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Transaction is what a parser must produce. Nil means "not stated in the alert".
type Transaction struct {
	IsTransaction bool     `json:"is_transaction"`
	Amount        *float64 `json:"amount"`
	Currency      *string  `json:"currency"`
	Direction     *string  `json:"direction"`
	Counterparty  *string  `json:"counterparty"`
	Date          *string  `json:"date"` // YYYY-MM-DD
	BalanceAfter  *float64 `json:"balance_after"`
	Account       *string  `json:"account"` // last 4 digits of the owner's account or card, or fewer if fewer are shown
}

type Sample struct {
	Text     string      `json:"text"`
	Holdout  bool        `json:"holdout,omitempty"`
	Expected Transaction `json:"expected"`

	// Private samples come from testdata/private, which git ignores. They may be
	// used for training, but their text must never be shown publicly.
	Private bool `json:"-"`
}

type Bank struct {
	Name    string
	Samples []Sample
}

var bankName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Banks lists the bank names found in dir and dir/private.
func Banks(dir string) ([]string, error) {
	seen := map[string]bool{}
	for _, d := range []string{dir, filepath.Join(dir, "private")} {
		entries, err := os.ReadDir(d)
		if errors.Is(err, fs.ErrNotExist) && d != dir {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".json")
			if ok && !e.IsDir() && bankName.MatchString(name) {
				seen[name] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// ValidName reports whether a name can be used for a bank.
func ValidName(name string) bool { return len(name) <= 40 && bankName.MatchString(name) }

// Exists reports whether a bank already has samples.
func Exists(dir, name string) bool {
	for _, p := range []string{filepath.Join(dir, name+".json"), filepath.Join(dir, "private", name+".json")} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// SavePrivate writes a new bank's samples to dir/private. It never replaces one.
func SavePrivate(dir, name string, samples []Sample) error {
	if !ValidName(name) || Exists(dir, name) {
		return fmt.Errorf("cannot create bank %q", name)
	}
	data, err := json.MarshalIndent(samples, "", " ")
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "private")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	// Link fails if the bank appeared meanwhile.
	return os.Link(tmp.Name(), filepath.Join(dir, name+".json"))
}

// AddPrivate adds samples to a bank that already exists, for when its texts
// change. Earlier samples are kept, so the new parser must read both.
func AddPrivate(dir, name string, samples []Sample) error {
	if !ValidName(name) || !Exists(dir, name) {
		return fmt.Errorf("no bank %q to add to", name)
	}
	dir = filepath.Join(dir, "private")
	path := filepath.Join(dir, name+".json")
	old, err := readFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := json.MarshalIndent(append(old, samples...), "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".add-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Load reads a bank's public samples plus any private ones.
func Load(dir, name string) (*Bank, error) {
	if !bankName.MatchString(name) {
		return nil, fmt.Errorf("invalid bank name %q", name)
	}
	b := &Bank{Name: name}
	found := false
	for _, private := range []bool{false, true} {
		path := filepath.Join(dir, name+".json")
		if private {
			path = filepath.Join(dir, "private", name+".json")
		}
		samples, err := readFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		found = true
		for _, s := range samples {
			s.Private = private
			b.Samples = append(b.Samples, s)
		}
	}
	if !found {
		return nil, fmt.Errorf("no samples for bank %q in %s", name, dir)
	}
	return b, nil
}

func readFile(path string) ([]Sample, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var samples []Sample
	if err := dec.Decode(&samples); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data", path)
	}
	for i, s := range samples {
		if err := s.Validate(); err != nil {
			return nil, fmt.Errorf("%s: sample %d: %w", path, i, err)
		}
	}
	return samples, nil
}

var (
	isoDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	digits  = regexp.MustCompile(`^\d{2,4}$`)
)

// Validate checks that a sample is labelled sensibly.
func (s Sample) Validate() error {
	e := s.Expected
	switch {
	case strings.TrimSpace(s.Text) == "":
		return errors.New("empty text")
	case !e.IsTransaction:
		if e.Amount != nil || e.Currency != nil || e.Direction != nil || e.Counterparty != nil || e.Date != nil || e.BalanceAfter != nil || e.Account != nil {
			return errors.New("non-transaction must have null fields")
		}
	case e.Amount == nil || e.Currency == nil || e.Direction == nil:
		return errors.New("transaction needs amount, currency and direction")
	case *e.Direction != "debit" && *e.Direction != "credit":
		return fmt.Errorf("bad direction %q", *e.Direction)
	case e.Date != nil && !isoDate.MatchString(*e.Date):
		return fmt.Errorf("bad date %q", *e.Date)
	case e.Account != nil && !digits.MatchString(*e.Account):
		return fmt.Errorf("bad account %q", *e.Account)
	}
	return nil
}

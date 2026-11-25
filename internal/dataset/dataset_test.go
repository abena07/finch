package dataset

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const real = "../../testdata"

func TestPublicSamples(t *testing.T) {
	names, err := Banks(real)
	if err != nil || len(names) < 5 {
		t.Fatalf("banks %v, err %v", names, err)
	}
	for _, name := range names {
		b, err := Load(real, name)
		if err != nil {
			t.Fatal(err)
		}
		hold, total := 0, 0
		seen := map[string]bool{}
		for i, s := range b.Samples {
			if s.Private {
				continue
			}
			total++
			if s.Holdout {
				hold++
			}
			if seen[s.Text] {
				t.Errorf("%s #%d: duplicate text", name, i)
			}
			seen[s.Text] = true
			// Labels must be readable from the text, or no parser could pass.
			plain := strings.ReplaceAll(s.Text, ",", "")
			for _, m := range []*float64{s.Expected.Amount, s.Expected.BalanceAfter} {
				if m != nil && !strings.Contains(plain, strconv.FormatFloat(*m, 'f', -1, 64)) {
					t.Errorf("%s #%d: %v not in text", name, i, *m)
				}
			}
			if a := s.Expected.Account; a != nil && !strings.Contains(s.Text, *a) {
				t.Errorf("%s #%d: account %s not in text", name, i, *a)
			}
			if c := s.Expected.Counterparty; c != nil && !strings.Contains(s.Text, *c) {
				t.Errorf("%s #%d: %q not in text", name, i, *c)
			}
		}
		if total > 0 && (total < 15 || hold < 5) {
			t.Errorf("%s: %d samples, %d held out; want at least 15 and 5", name, total, hold)
		}
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateSamplesKeepTheirSplit(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a-bank.json"), `[{"text":"public","expected":{"is_transaction":false}}]`)
	write(t, filepath.Join(dir, "private", "a-bank.json"), `[
		{"text":"practice","expected":{"is_transaction":false}},
		{"text":"exam","holdout":true,"expected":{"is_transaction":false}}]`)
	b, err := Load(dir, "a-bank")
	if err != nil {
		t.Fatal(err)
	}
	want := []Sample{{Text: "public"}, {Text: "practice", Private: true}, {Text: "exam", Private: true, Holdout: true}}
	if !reflect.DeepEqual(b.Samples, want) {
		t.Fatalf("got %+v", b.Samples)
	}
}

func TestLoadRejects(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{
		"typo":      `[{"text":"x","expcted":{}}]`,
		"empty":     `[{"text":" ","expected":{"is_transaction":false}}]`,
		"no-amount": `[{"text":"x","expected":{"is_transaction":true}}]`,
		"bad-dir":   `[{"text":"x","expected":{"is_transaction":true,"amount":1,"currency":"USD","direction":"up"}}]`,
		"trailing":  `[] []`,
	} {
		write(t, filepath.Join(dir, name+".json"), data)
		if _, err := Load(dir, name); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	for _, name := range []string{"../etc/passwd", "", "A", "missing"} {
		if _, err := Load(dir, name); err == nil {
			t.Errorf("%q: want error", name)
		}
	}
}

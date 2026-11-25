package alerts

import (
	"regexp"
	"strings"

	"github.com/abena07/finch/internal/dataset"
)

var word = regexp.MustCompile(`[\p{L}£$€₵₦]+`)

func words(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range word.FindAllString(strings.ToLower(text), -1) {
		out[w] = true
	}
	return out
}

// Suggest guesses a bank by comparing the words of a text with each bank's
// samples. It returns "" when nothing is close or two banks are too close to call.
func Suggest(dir, text string) (string, error) {
	in := words(text)
	names, err := dataset.Banks(dir)
	if err != nil {
		return "", err
	}
	var best, second float64
	bank := ""
	for _, name := range names {
		b, err := dataset.Load(dir, name)
		if err != nil {
			return "", err
		}
		var top float64
		for _, s := range b.Samples {
			have, both := words(s.Text), 0
			for w := range in {
				if have[w] {
					both++
				}
			}
			if all := len(in) + len(have) - both; all > 0 {
				top = max(top, float64(both)/float64(all))
			}
		}
		switch {
		case top > best:
			best, second, bank = top, best, name
		case top > second:
			second = top
		}
	}
	if best < 0.4 || best-second < 0.05 {
		return "", nil
	}
	return bank, nil
}

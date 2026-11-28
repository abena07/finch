// Package llm defines the model call finch needs: text in, text out, no tools.
package llm

import "context"

type Request struct {
	Kind      string // "mutate", "decide", "label", "note", "link", "relearn" or "notify"
	System    string
	Prompt    string
	MaxTokens int
}

type Response struct {
	Text      string
	Model     string
	InTokens  int
	OutTokens int
}

type Client interface {
	Complete(ctx context.Context, r Request) (Response, error)
}

// Error describes a failed call.
type Error struct {
	Err       error
	Permanent bool // retrying cannot help
	Unbilled  bool // certain that no tokens were charged
	Billed    bool // the response reports exactly what was charged
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// prices are US dollars per million tokens, for prompts up to 100k tokens.
var prices = map[string][2]float64{"claude-haiku-5-5": {0.10, 0.50}}

// CostUSD is 0 for unknown models, including the fake.
func CostUSD(model string, in, out int) float64 {
	p := prices[model]
	return (float64(in)*p[0] + float64(out)*p[1]) / 1e6
}

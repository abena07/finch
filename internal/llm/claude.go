package llm

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const gateway = "https://api.sprites.dev/v1/gateway/anthropic/"

// Claude calls the Messages API through a Sprites connector. It only works from
// a Sprite the connector allows, and holds no key: the gateway adds it.
type Claude struct {
	client anthropic.Client
	model  string
}

var connectionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func NewClaude(connection, model string) (*Claude, error) {
	if !connectionID.MatchString(connection) {
		return nil, fmt.Errorf("invalid connection id %q", connection)
	}
	return newClaude(gateway+connection+"/", model), nil
}

func newClaude(base, model string) *Claude {
	return &Claude{model: model, client: anthropic.NewClient(
		option.WithBaseURL(base),
		// The gateway supplies the credential, so never send one from here.
		option.WithAPIKey("unused"),
		option.WithHeaderDel("X-Api-Key"),
		option.WithHeaderDel("Authorization"),
		// The engine retries, so that every attempt is counted in the budget.
		option.WithMaxRetries(0),
		option.WithRequestTimeout(3*time.Minute),
	)}
}

func (c *Claude) Complete(ctx context.Context, r Request) (Response, error) {
	msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:        c.model,
		MaxTokens:    int64(r.MaxTokens),
		System:       []anthropic.TextBlockParam{{Text: r.System}},
		Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(r.Prompt))},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
	})
	if err != nil {
		return Response{Model: c.model}, classify(err)
	}
	u := msg.Usage
	res := Response{Model: c.model, OutTokens: int(u.OutputTokens),
		InTokens: int(u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens)}
	var b strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	res.Text = b.String()
	// These replies were billed, so report their tokens along with the error.
	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return res, &Error{Err: errors.New("claude declined"), Permanent: true, Billed: true}
	case anthropic.StopReasonMaxTokens:
		return res, &Error{Err: errors.New("reply was cut off"), Permanent: true, Billed: true}
	}
	return res, nil
}

func classify(err error) error {
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return &Error{Err: err} // network trouble: it may have been billed
	}
	switch s := api.StatusCode; {
	case s == 429 || s == 529:
		return &Error{Err: err, Unbilled: true}
	case s == 408 || s == 409 || s >= 500:
		return &Error{Err: err}
	default:
		return &Error{Err: err, Permanent: true, Unbilled: true}
	}
}

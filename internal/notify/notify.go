// Package notify tells the owner's phone about changes worth knowing at once:
// a double charge, a price rise, or a charge after cancelling.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Sender posts a notification to ntfy, or to a discord or slack webhook.
type Sender struct {
	URL    string
	Client *http.Client
}

// Valid reports whether a notification address can be used.
func Valid(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("FINCH_NOTIFY must be an https address")
	}
	return nil
}

func (s *Sender) Send(ctx context.Context, title, body string) error {
	u, err := url.Parse(s.URL)
	if err != nil {
		return err
	}
	var req *http.Request
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "discord.com" || host == "discordapp.com":
		b, _ := json.Marshal(map[string]string{"content": "**" + title + "**\n" + body})
		req, err = http.NewRequestWithContext(ctx, "POST", s.URL, bytes.NewReader(b))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	case host == "hooks.slack.com":
		b, _ := json.Marshal(map[string]string{"text": "*" + title + "*\n" + body})
		req, err = http.NewRequestWithContext(ctx, "POST", s.URL, bytes.NewReader(b))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	default: // ntfy: the body is the message, the title a header
		req, err = http.NewRequestWithContext(ctx, "POST", s.URL, strings.NewReader(body))
		if err == nil {
			req.Header.Set("Title", title)
			req.Header.Set("Tags", "bird")
		}
	}
	if err != nil {
		return err
	}
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		return fmt.Errorf("notification refused: %s", res.Status)
	}
	return nil
}

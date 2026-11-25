// Package awake keeps the Sprite finch runs on from pausing during a run.
package awake

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const socket = "/.sprite/api.sock"

// Hold keeps this Sprite awake until release is called. The hold lasts 2 minutes
// and is renewed, so after a crash it ends by itself. Outside a Sprite it does
// nothing.
func Hold(ctx context.Context) (release func(), err error) {
	if _, err := os.Stat(socket); err != nil {
		return func() {}, nil
	}
	return hold(ctx, socket, 30*time.Second)
}

func hold(ctx context.Context, path string, every time.Duration) (func(), error) {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
	do := func(ctx context.Context, method, body string) error {
		req, err := http.NewRequestWithContext(ctx, method, "http://sprite/v1/tasks/finch", strings.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode >= 300 {
			return fmt.Errorf("sprite task: HTTP %d", res.StatusCode)
		}
		return nil
	}
	const renew = `{"expire":"2m"}`
	if err := do(ctx, http.MethodPut, renew); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = do(ctx, http.MethodPut, renew) // the next tick tries again
			}
		}
	}()
	return func() {
		cancel()
		<-done
		_ = do(context.Background(), http.MethodDelete, "")
	}, nil
}

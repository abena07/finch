// Package retry runs an operation with exponential backoff.
package retry

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

type Policy struct {
	Attempts int
	Base     time.Duration // first wait, doubled each time, with jitter
	Max      time.Duration
}

type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

// Permanent marks an error that must not be retried.
func Permanent(err error) error { return permanent{err} }

// Do calls f until it succeeds, fails permanently, runs out of attempts, or ctx
// ends. f receives the attempt number, starting at 1.
func Do(ctx context.Context, p Policy, f func(attempt int) error) error {
	wait := p.Base
	for attempt := 1; ; attempt++ {
		err := f(attempt)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var perm permanent
		if errors.As(err, &perm) {
			return perm.error
		}
		if attempt >= p.Attempts {
			return err
		}
		d := wait
		if d > 0 {
			d = d/2 + rand.N(d/2+1)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
		if wait *= 2; p.Max > 0 && wait > p.Max {
			wait = p.Max
		}
	}
}

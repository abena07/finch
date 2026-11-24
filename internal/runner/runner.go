// Package runner executes creature parsers. A creature sees only alert texts,
// never the expected answers.
package runner

import "context"

type Failure string

const (
	OK      Failure = ""
	Timeout Failure = "timeout"
	Crash   Failure = "crash"
	// TooBig means stdout went over MaxOutput.
	TooBig Failure = "output_too_big"
)

// MaxOutput caps the stdout and stderr kept from one run.
const MaxOutput = 64 << 10

type Output struct {
	Stdout  []byte
	Stderr  []byte
	Failure Failure
}

// Runner runs a parser once per text, in order. Misbehaving parsers show up as
// Output.Failure. The error is for infrastructure problems, which must never be
// counted against a creature's fitness.
type Runner interface {
	Run(ctx context.Context, parser []byte, texts []string) ([]Output, error)
}

// Package creature runs untrusted parsers inside a creature Sprite.
package creature

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/abena07/finch/internal/runner"
)

//go:embed sandbox.py
var sandboxPy string

//go:embed check.py
var checkPy string

const baseline = "finch-baseline"

// Machine is the part of a Sprite the runner needs.
type Machine interface {
	// NetworkDenied reports whether the policy blocks every domain.
	NetworkDenied(ctx context.Context) (bool, error)
	DenyNetwork(ctx context.Context) error
	// Checkpoint returns the ID of the checkpoint with this comment, or "".
	Checkpoint(ctx context.Context, comment string) (string, error)
	CreateCheckpoint(ctx context.Context, comment string) error
	Restore(ctx context.Context, id string) error
	// Exec runs a command and returns its stdout. A non-zero exit is an error.
	Exec(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
}

// Runner implements runner.Runner on one creature Sprite. Every Run starts from
// the clean baseline, restored just before it or ahead of time by Reset. It fails closed: if the network is not blocked or the
// sandbox check fails, nothing runs.
type Runner struct {
	Machine Machine
	Timeout time.Duration // per text, default 5s

	mu    sync.Mutex
	base  string
	clean bool // reset since the last parser ran, by this process
}

type job struct {
	Parser  string   `json:"parser"`
	Check   string   `json:"check"`
	Texts   []string `json:"texts"`
	Timeout float64  `json:"timeout"`
	Cap     int      `json:"cap"`
}

type reply struct {
	Error   string `json:"error"`
	Results []struct {
		Stdout  []byte         `json:"stdout"` // base64 in JSON
		Stderr  []byte         `json:"stderr"`
		Failure runner.Failure `json:"failure"`
	} `json:"results"`
}

func (r *Runner) Run(ctx context.Context, parser []byte, texts []string) ([]runner.Output, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(texts) == 0 {
		return nil, nil
	}
	if err := r.prepare(ctx, true); err != nil {
		return nil, fmt.Errorf("prepare creature: %w", err)
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	in, err := json.Marshal(job{string(parser), checkPy, texts, timeout.Seconds(), runner.MaxOutput})
	if err != nil {
		return nil, err
	}
	r.clean = false
	// The sandbox limits each text. These outer limits cover the whole job, on
	// the Sprite and here, because a command outlives a dropped connection.
	limit := time.Duration(len(texts)+1)*(timeout+3*time.Second) + 30*time.Second
	ctx, cancel := context.WithTimeout(ctx, limit+15*time.Second)
	defer cancel()
	out, err := r.Machine.Exec(ctx, in, "sudo", "-n", "timeout", "-k", "5", fmt.Sprint(int(limit.Seconds())),
		"python3", "-I", "-c", sandboxPy)
	if err != nil {
		return nil, fmt.Errorf("run in creature: %w", err)
	}
	var rep reply
	if err := json.Unmarshal(out, &rep); err != nil {
		return nil, fmt.Errorf("creature reply: %w", err)
	}
	if rep.Error != "" {
		return nil, errors.New("creature: " + rep.Error)
	}
	if len(rep.Results) != len(texts) {
		return nil, fmt.Errorf("creature returned %d results for %d texts", len(rep.Results), len(texts))
	}
	outs := make([]runner.Output, len(texts))
	for i, res := range rep.Results {
		outs[i] = runner.Output{Stdout: res.Stdout, Stderr: res.Stderr, Failure: res.Failure}
	}
	return outs, nil
}

// Reset cleans the creature ahead of time, so the next Run starts sooner.
func (r *Runner) Reset(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.prepare(ctx, false)
}

// prepare checks that the network is blocked and, unless this process has reset
// the creature since a parser last ran, restores the clean baseline.
func (r *Runner) prepare(ctx context.Context, timing bool) error {
	start := time.Now()
	was := r.clean
	defer func() {
		if timing {
			log.Printf("creature: ready in %.1fs (already clean: %t)", time.Since(start).Seconds(), was)
		}
	}()
	denied, err := r.Machine.NetworkDenied(ctx)
	if err != nil {
		return err
	}
	if !denied {
		r.clean = false // something changed the policy, so trust nothing
		if err := r.Machine.DenyNetwork(ctx); err != nil {
			return err
		}
		if denied, err = r.Machine.NetworkDenied(ctx); err != nil || !denied {
			return errors.Join(errors.New("network is not blocked"), err)
		}
	}
	if r.clean && denied {
		return nil
	}
	if r.base == "" {
		if r.base, err = r.Machine.Checkpoint(ctx, baseline); err != nil {
			return err
		}
	}
	if r.base == "" {
		if err := r.Machine.CreateCheckpoint(ctx, baseline); err != nil {
			return err
		}
		if r.base, err = r.Machine.Checkpoint(ctx, baseline); err != nil || r.base == "" {
			return errors.Join(errors.New("baseline checkpoint not found"), err)
		}
	}
	if err := r.Machine.Restore(ctx, r.base); err != nil {
		return err
	}
	// /tmp is a separate disk that a restore does not touch.
	if _, err = r.Machine.Exec(ctx, nil, "sudo", "-n", "find", "/tmp", "-mindepth", "1", "-delete"); err != nil {
		return err
	}
	r.clean = true
	return nil
}

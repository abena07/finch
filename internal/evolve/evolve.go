// Package evolve runs the evolution loop. All progress lives in the store, so a
// run can stop at any point and resume.
package evolve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/retry"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/score"
	"github.com/abena07/finch/internal/store"
)

type Config struct {
	Children       int     `json:"children"`
	Survivors      int     `json:"survivors"`
	MaxGenerations int     `json:"max_generations"`
	Target         float64 `json:"target"` // train accuracy
	TokenBudget    int     `json:"token_budget"`
}

func DefaultConfig() Config {
	return Config{Children: 4, Survivors: 2, MaxGenerations: 8, Target: 0.95, TokenBudget: 200_000}
}

func (c Config) validate() error {
	if c.Children < 1 || c.Children > 16 || c.Survivors < 1 || c.Survivors > 16 ||
		c.MaxGenerations < 1 || c.MaxGenerations > 50 || c.Target <= 0 || c.Target > 1 || c.TokenBudget < 0 {
		return fmt.Errorf("invalid config %+v", c)
	}
	return nil
}

type Engine struct {
	Store  *store.Store
	Runner runner.Runner
	LLM    llm.Client
	Retry  retry.Policy

	// checkpoint lets tests simulate a crash between any two steps.
	checkpoint func(step string) error
}

func (e *Engine) at(step string) error {
	if e.checkpoint != nil {
		return e.checkpoint(step)
	}
	return nil
}

// SampleHash identifies a bank's samples. A run records it at the start.
func SampleHash(bank *dataset.Bank) (string, error) {
	raw, err := json.Marshal(bank.Samples)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Evolve resumes the bank's unfinished run, or starts a new one. An error leaves
// the run resumable.
func (e *Engine) Evolve(ctx context.Context, bank *dataset.Bank, cfg Config, ancestor string) (*store.Run, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	train := 0
	for _, s := range bank.Samples {
		if !s.Holdout {
			train++
		}
	}
	if train == 0 {
		return nil, fmt.Errorf("bank %s has no train samples", bank.Name)
	}
	if e.Retry.Attempts == 0 {
		e.Retry = retry.Policy{Attempts: 4, Base: time.Second, Max: 20 * time.Second}
	}
	samples, err := SampleHash(bank)
	if err != nil {
		return nil, err
	}

	run, err := e.Store.Running(bank.Name)
	if err != nil {
		return nil, err
	}
	if run != nil && run.Samples != samples {
		// Old scores no longer mean anything.
		if err := e.Store.FinishRun(run.ID, "abandoned", "samples_changed", 0); err != nil {
			return nil, err
		}
		run = nil
	}
	if run == nil {
		run, err = e.Store.StartRun(bank.Name, samples, cfg, ancestor)
	} else {
		err = json.Unmarshal(run.Config, &cfg) // a resumed run keeps its limits
	}
	if err != nil {
		return nil, err
	}
	if err := e.loop(ctx, run, bank, cfg); err != nil {
		return nil, err
	}
	return e.Store.Run(run.ID)
}

func (e *Engine) loop(ctx context.Context, run *store.Run, bank *dataset.Bank, cfg Config) error {
	gens, err := e.Store.Generations(run.ID)
	if err != nil {
		return err
	}
	for gen := gens[len(gens)-1].Gen; ; gen++ {
		reason, err := e.generation(ctx, run, bank, cfg, gen)
		if err != nil {
			return err
		}
		d, err := e.decide(ctx, run, cfg, gen)
		if err != nil {
			return err
		}
		cs, err := e.Store.Creatures(run.ID)
		if err != nil {
			return err
		}
		best := ranked(cs)[0]
		switch {
		case best.Train >= cfg.Target:
			reason = "target"
		case reason == "" && gen >= cfg.MaxGenerations:
			reason = "generations"
		case reason == "" && d.Action == "stop":
			reason = "scientist_stop"
		case reason == "" && d.Action == "ask":
			reason = "needs_examples"
		}
		if err := e.at("before finish"); err != nil {
			return err
		}
		if reason != "" {
			return e.Store.FinishRun(run.ID, "done", reason, best.ID)
		}
		if err := e.Store.StartGeneration(run.ID, gen+1); err != nil {
			return err
		}
	}
}

// generation does whatever work is left in gen. A non-empty reason means the run
// cannot continue after it.
func (e *Engine) generation(ctx context.Context, run *store.Run, bank *dataset.Bank, cfg Config, gen int) (reason string, err error) {
	cs, err := e.Store.Creatures(run.ID)
	if err != nil {
		return "", err
	}
	gens, err := e.Store.Generations(run.ID)
	if err != nil {
		return "", err
	}
	born := map[int]*store.Creature{}
	var parents []*store.Creature
	for _, c := range cs {
		if c.Gen == gen {
			born[c.Slot] = c
		} else if c.Alive {
			parents = append(parents, c)
		}
	}
	closed := gens[gen].Finished
	slots := cfg.Children
	if gen == 0 {
		slots = 1
	}
	parents = ranked(parents)
	if gen > 0 {
		if d := gens[gen-1].Decision; d != nil && d.Action == "branch" {
			// The chosen finch breeds first, even if it died, alongside the best.
			for _, c := range cs {
				if c.ID == d.Creature {
					parents = []*store.Creature{c, parents[0]}
				}
			}
		}
	}

	hatched := 0
	for slot := range slots {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		c := born[slot]
		if c == nil {
			if closed {
				// The budget ran out before this slot.
				reason = "budget"
				break
			}
			c, err = e.mutate(ctx, run, cfg, parents[slot%len(parents)], gen, slot)
			if errors.Is(err, store.ErrBudget) {
				reason = "budget"
				break
			}
			if err != nil {
				return "", err
			}
		}
		if c.Status == "hatched" {
			if err := e.evaluate(ctx, c, bank); err != nil {
				return "", err
			}
		}
		if c.Status == "scored" {
			hatched++
		}
	}
	if reason == "" && hatched == 0 {
		reason = "llm_unavailable"
	}
	if closed {
		return reason, nil
	}

	if cs, err = e.Store.Creatures(run.ID); err != nil {
		return "", err
	}
	var dead []int64
	for i, c := range ranked(cs) {
		if i >= cfg.Survivors && c.Alive {
			dead = append(dead, c.ID)
		}
	}
	if err := e.at("before selection"); err != nil {
		return "", err
	}
	return reason, e.Store.FinishGeneration(run.ID, gen, dead)
}

// ranked returns living, scored creatures, best first. Only train accuracy
// counts. Ties go to the shorter parser, then the older one.
func ranked(cs []*store.Creature) []*store.Creature {
	var out []*store.Creature
	for _, c := range cs {
		if c.Alive && c.Status == "scored" {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Train != b.Train {
			return a.Train > b.Train
		}
		if len(a.Code) != len(b.Code) {
			return len(a.Code) < len(b.Code)
		}
		return a.ID < b.ID
	})
	return out
}

func (e *Engine) mutate(ctx context.Context, run *store.Run, cfg Config, parent *store.Creature, gen, slot int) (*store.Creature, error) {
	c := &store.Creature{Run: run.ID, Gen: gen, Slot: slot, Parent: parent.ID, Status: "hatched"}
	var code string
	err := e.call(ctx, run, cfg, gen, slot, mutateRequest(parent, slot), func(text string) (err error) {
		code, err = extractCode(text)
		return err
	})
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, store.ErrBudget), errors.Is(err, errCrash):
		return nil, err
	case err != nil:
		c.Status = "stillborn" // recorded, so a resume does not pay for it again
	default:
		c.Code = code
	}
	if err := e.at("before hatch"); err != nil {
		return nil, err
	}
	return c, e.Store.Hatch(c)
}

// errCrash marks store failures and simulated crashes inside call.
var errCrash = errors.New("stopped mid-call")

// call makes one LLM request with retries. Every attempt is reserved against the
// budget before it is sent.
func (e *Engine) call(ctx context.Context, run *store.Run, cfg Config, gen, slot int, req llm.Request, use func(string) error) error {
	// Two bytes per token overestimates the input for the text we send.
	reserve := (len(req.System)+len(req.Prompt))/2 + req.MaxTokens
	return retry.Do(ctx, e.Retry, func(int) error {
		id, err := e.Store.BeginCall(run.ID, gen, slot, req.Kind, reserve, cfg.TokenBudget)
		if errors.Is(err, store.ErrBudget) {
			return retry.Permanent(err)
		}
		if err == nil {
			err = e.at("after reserve")
		}
		if err != nil {
			return retry.Permanent(errors.Join(errCrash, err))
		}
		res, callErr := e.LLM.Complete(ctx, req)
		done := store.CallDone{Model: res.Model, In: res.InTokens, Out: res.OutTokens, Err: callErr}
		var le *llm.Error
		if errors.As(callErr, &le) {
			done.Known = le.Unbilled || le.Billed
		}
		if callErr == nil {
			callErr = use(res.Text)
		}
		if err := e.Store.FinishCall(id, done); err != nil {
			return retry.Permanent(errors.Join(errCrash, err))
		}
		if le != nil && le.Permanent {
			return retry.Permanent(callErr)
		}
		return callErr
	})
}

func (e *Engine) evaluate(ctx context.Context, c *store.Creature, bank *dataset.Bank) error {
	var rep *score.Report
	err := retry.Do(ctx, e.Retry, func(int) (err error) {
		rep, err = score.Evaluate(ctx, e.Runner, []byte(c.Code), bank)
		return err
	})
	if err != nil {
		return fmt.Errorf("evaluate creature %d: %w", c.ID, err)
	}
	c.Train, c.Holdout = rep.Train.Accuracy, rep.Holdout.Accuracy
	c.Failures = map[string]int{}
	for f, n := range rep.Train.Failures {
		c.Failures[string(f)] += n
	}
	for _, r := range rep.Results {
		if r.Sample.Holdout || len(r.Wrong) == 0 {
			continue // held-out samples must never reach a prompt
		}
		m := store.Mistake{Text: r.Sample.Text, Wrong: r.Wrong, Failure: string(r.Failure)}
		if m.Expected, err = json.Marshal(r.Sample.Expected); err != nil {
			return err
		}
		if r.Got != nil {
			if m.Got, err = json.Marshal(r.Got); err != nil {
				return err
			}
		}
		c.Mistakes = append(c.Mistakes, m)
	}
	if err := e.at("before score"); err != nil {
		return err
	}
	if err := e.Store.SaveScore(c); err != nil {
		return err
	}
	c.Status = "scored"
	return nil
}

// decide asks the scientist what to do next. A failed call means "continue".
func (e *Engine) decide(ctx context.Context, run *store.Run, cfg Config, gen int) (store.Decision, error) {
	gens, err := e.Store.Generations(run.ID)
	if err != nil {
		return store.Decision{}, err
	}
	if gen == 0 {
		return store.Decision{Action: "continue"}, nil
	}
	if d := gens[gen].Decision; d != nil {
		return *d, nil
	}
	cs, err := e.Store.Creatures(run.ID)
	if err != nil {
		return store.Decision{}, err
	}
	d, journal := store.Decision{Action: "continue"}, ""
	err = e.call(ctx, run, cfg, gen, -1, decideRequest(run.Bank, cfg, gen, cs), func(text string) error {
		d, journal = parseDecision(text, gen, cs)
		return nil
	})
	if ctx.Err() != nil {
		return d, ctx.Err()
	}
	if errors.Is(err, errCrash) {
		return d, err
	}
	if err := e.at("before decision"); err != nil {
		return d, err
	}
	return d, e.Store.SaveDecision(run.ID, gen, d, journal)
}

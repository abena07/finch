package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	sprites "github.com/superfly/sprites-go"

	"github.com/abena07/finch/internal/awake"
	"github.com/abena07/finch/internal/creature"
	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/evolve"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/store"
)

// pick chooses the LLM and where its parsers run. Claude's parsers only ever run
// in a creature. The fake's are prepared code, so they are safe locally.
func pick(model, creatureName string, env func(string) string) (llm.Client, runner.Runner, error) {
	switch {
	case model == "fake" && creatureName == "":
		return llm.Fake{}, runner.Local{Timeout: 5 * time.Second}, nil
	case model != "fake" && model != "claude":
		return nil, nil, fmt.Errorf("unknown llm %q", model)
	case creatureName == "":
		return nil, nil, errors.New("claude needs -creature: its parsers never run locally")
	}
	var client llm.Client = llm.Fake{}
	if model == "claude" {
		c, err := llm.NewClaude(env("ANTHROPIC_CONNECTION_ID"), "claude-haiku-5-5")
		if err != nil {
			return nil, nil, fmt.Errorf("ANTHROPIC_CONNECTION_ID: %w", err)
		}
		client = c
	}
	token := env("SPRITES_TOKEN")
	if token == "" {
		return nil, nil, errors.New("SPRITES_TOKEN is not set")
	}
	m, err := creature.NewSprite(sprites.New(token), creatureName)
	if err != nil {
		return nil, nil, err
	}
	return client, &creature.Runner{Machine: m, Timeout: 5 * time.Second}, nil
}

func evolveCmd(ctx context.Context, args []string) (err error) {
	cfg := evolve.DefaultConfig()
	fs := flag.NewFlagSet("evolve", flag.ContinueOnError)
	name := fs.String("bank", "", "bank to evolve (required)")
	dir := fs.String("testdata", "testdata", "sample directory")
	ancestor := fs.String("ancestor", "creatures/ancestor.py", "starting parser")
	path := fs.String("db", "finch.db", "database file")
	model := fs.String("llm", "fake", "fake or claude")
	creatureName := fs.String("creature", "", "creature sprite to run parsers in")
	limit := fs.Duration("limit", 10*time.Minute, "stop after this long (the run can be resumed)")
	fs.IntVar(&cfg.Children, "children", cfg.Children, "children per generation")
	fs.IntVar(&cfg.MaxGenerations, "generations", cfg.MaxGenerations, "generation limit")
	fs.IntVar(&cfg.TokenBudget, "budget", cfg.TokenBudget, "token limit for the run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" {
		return errors.New("-bank is required")
	}
	client, run, err := pick(*model, *creatureName, os.Getenv)
	if err != nil {
		return err
	}
	bank, err := dataset.Load(*dir, *name)
	if err != nil {
		return err
	}
	src, err := os.ReadFile(*ancestor)
	if err != nil {
		return err
	}
	st, err := store.Open(*path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	if run, err := st.Running(*name); err != nil {
		return err
	} else if run != nil {
		fmt.Printf("resuming run %d with its original limits\n", run.ID)
	}
	ctx, cancel := context.WithTimeout(ctx, *limit)
	defer cancel()
	release, err := awake.Hold(ctx)
	if err != nil {
		return err
	}
	defer release()
	e := &evolve.Engine{Store: st, Runner: run, LLM: client}
	done, err := e.Evolve(ctx, bank, cfg, string(src))
	if err != nil {
		return fmt.Errorf("%w (run the same command to resume)", err)
	}
	return printRun(st, done)
}

func printRun(st *store.Store, run *store.Run) error {
	cs, err := st.Creatures(run.ID)
	if err != nil {
		return err
	}
	gens, err := st.Generations(run.ID)
	if err != nil {
		return err
	}
	usage, err := st.Usage(run.ID)
	if err != nil {
		return err
	}
	for _, g := range gens {
		fmt.Printf("generation %d  %.1fs\n", g.Gen, float64(g.Millis)/1000)
		for _, c := range cs {
			if c.Gen != g.Gen {
				continue
			}
			mark := " "
			if c.ID == run.Best {
				mark = "*"
			}
			bad := 0
			for _, n := range c.Failures {
				bad += n
			}
			fmt.Printf(" %s finch %-3d parent %-3d train %5.1f%%  holdout %5.1f%%  failures %d  %s\n",
				mark, c.ID, c.Parent, 100*c.Train, 100*c.Holdout, bad, c.Status)
		}
	}
	for _, g := range gens {
		if g.Decision != nil && (g.Decision.Action != "continue" || g.Decision.Reason != "") {
			fmt.Printf("generation %d decision: %s. %s\n", g.Gen, g.Decision.Action, g.Decision.Reason)
		}
	}
	for _, u := range usage {
		fmt.Printf("llm %s: %d calls, %d errors, %d in, %d out, $%.4f\n",
			u.Model, u.Calls, u.Errors, u.In, u.Out, llm.CostUSD(u.Model, u.In, u.Out))
	}
	fmt.Printf("%s: stopped by %s\n", run.Bank, run.Reason)
	return nil
}

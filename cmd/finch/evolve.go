package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/evolve"
	"github.com/abena07/finch/internal/llm"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/store"
)

// evolveCmd runs locally with the fake LLM only: its parsers are made of prepared
// code, so they are safe outside a sandbox.
func evolveCmd(ctx context.Context, args []string) (err error) {
	cfg := evolve.DefaultConfig()
	fs := flag.NewFlagSet("evolve", flag.ContinueOnError)
	name := fs.String("bank", "", "bank to evolve (required)")
	dir := fs.String("testdata", "testdata", "sample directory")
	ancestor := fs.String("ancestor", "creatures/ancestor.py", "starting parser")
	path := fs.String("db", "finch.db", "database file")
	fs.IntVar(&cfg.Children, "children", cfg.Children, "children per generation")
	fs.IntVar(&cfg.MaxGenerations, "generations", cfg.MaxGenerations, "generation limit")
	fs.IntVar(&cfg.TokenBudget, "budget", cfg.TokenBudget, "token limit for the run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" {
		return errors.New("-bank is required")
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
	e := &evolve.Engine{Store: st, Runner: runner.Local{Timeout: 5 * time.Second}, LLM: llm.Fake{}}
	run, err := e.Evolve(ctx, bank, cfg, string(src))
	if err != nil {
		return fmt.Errorf("%w (run the same command to resume)", err)
	}
	return printRun(st, run)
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

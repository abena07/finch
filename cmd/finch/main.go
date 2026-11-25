package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/runner"
	"github.com/abena07/finch/internal/score"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cmds := map[string]func(context.Context, []string) error{"score": scoreCmd, "evolve": evolveCmd, "serve": serveCmd}
	if len(os.Args) < 2 || cmds[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: finch score|evolve|serve [flags]")
		os.Exit(2)
	}
	if err := cmds[os.Args[1]](ctx, os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "finch:", err)
		os.Exit(1)
	}
}

func scoreCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("score", flag.ContinueOnError)
	parser := fs.String("parser", "creatures/ancestor.py", "parser to score (runs locally, trusted code only)")
	dir := fs.String("testdata", "testdata", "sample directory")
	only := fs.String("bank", "", "score one bank (default all)")
	timeout := fs.Duration("timeout", 5*time.Second, "time limit per sample")
	verbose := fs.Bool("v", false, "show what each sample got wrong")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := os.ReadFile(*parser)
	if err != nil {
		return err
	}
	names := []string{*only}
	if *only == "" {
		if names, err = dataset.Banks(*dir); err != nil {
			return err
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no banks in %s", *dir)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "bank\tsplit\tn\taccuracy\t"+strings.Join(score.Fields, "\t")+"\tfailures")
	var detail strings.Builder
	for _, name := range names {
		bank, err := dataset.Load(*dir, name)
		if err != nil {
			return err
		}
		rep, err := score.Evaluate(ctx, runner.Local{Timeout: *timeout}, src, bank)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		printSplit(w, name, "train", rep.Train)
		printSplit(w, name, "holdout", rep.Holdout)
		for i, r := range rep.Results {
			if len(r.Wrong) == 0 {
				continue
			}
			text := fmt.Sprintf("%q", r.Sample.Text)
			if r.Sample.Private {
				text = "(private)"
			}
			fmt.Fprintf(&detail, "%s #%d wrong=%s %s %s\n", name, i, strings.Join(r.Wrong, ","), r.Failure, text)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if *verbose {
		fmt.Print("\n", detail.String())
	}
	return nil
}

func printSplit(w *tabwriter.Writer, bank, split string, s score.Split) {
	if s.Samples == 0 {
		return
	}
	fmt.Fprintf(w, "%s\t%s\t%d\t%.1f%%", bank, split, s.Samples, 100*s.Accuracy)
	for _, f := range score.Fields {
		if v, ok := s.Fields[f]; ok {
			fmt.Fprintf(w, "\t%.0f%%", 100*v)
		} else {
			fmt.Fprint(w, "\t-")
		}
	}
	fmt.Fprintf(w, "\t%d\n", func() (n int) {
		for _, c := range s.Failures {
			n += c
		}
		return
	}())
}
